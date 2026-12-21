import * as React from "react";
import {
  Activity,
  Check,
  Copy,
  Ellipsis,
  Hash,
  Pencil,
  Reply,
  SmilePlus,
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
import { useChatRoom } from "../workstreams/chat-presentation";
import { ChatTraceDialog } from "./chat-trace-dialog";

const EMOJIS = ["👍", "❤️", "🎉", "👀", "✅", "😂"] as const;

export interface ChatMessageActionsProps {
  threadId: string;
  turnId: string;
  /** Per-bubble reaction key (e.g. "user", "assistant", or "assistant:<blockId>"). */
  messageKey?: string;
  text: string;
  isMine?: boolean;
  readOnly?: boolean;
  onEdit?: () => void;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
  timestampTooltip?: string;
  /** Render the hover timestamp inside the action row (e.g. for right-aligned user messages without a name line). */
  showTimestamp?: boolean;
}

/**
 * Capy-style hover/focus/tap actions attached to a bubble's top-right edge: React, Reply, Copy,
 * (Edit), More. Hidden at rest on both desktop and touch; revealed on hover, focus, open popup,
 * or touch tap/long-press without overlapping the next message (TON-242).
 */
export function ChatMessageActions({
  threadId,
  turnId,
  messageKey = DEFAULT_REACTION_MESSAGE_KEY,
  text,
  isMine = false,
  readOnly = false,
  onEdit,
  blocks,
  captainName,
  timestamp,
  timestampTooltip,
  showTimestamp = false,
}: ChatMessageActionsProps): React.JSX.Element {
  const restoreDraft = useComposerStore((state) => state.restoreDraft);
  const reactionsQuery = useTurnReactions(threadId, turnId);
  const reactionMutation = useSetTurnReaction();
  const me = useAuthMe({ staleTime: 60_000 });
  const room = useChatRoom();
  const [copied, setCopied] = React.useState(false);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const [reactOpen, setReactOpen] = React.useState(false);
  const [menuOpen, setMenuOpen] = React.useState(false);
  const canViewTrace = Boolean(blocks?.some((block) => block.kind === "tool_call"));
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
  const canReact = !readOnly && !isPendingTurn;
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
    const quote = text
      .trim()
      .split("\n")
      .map((line) => (line ? `> ${line}` : ">"))
      .join("\n");
    restoreDraft(threadId, `${quote}\n\n`);
    toast.success("Quote added to composer");
  };

  const copyLink = async () => {
    const base = typeof window === "undefined" ? "" : window.location.href.split("#")[0];
    if (await copyText(`${base}#turn-${turnId}`)) toast.success("Copied message link");
  };

  const copyId = async () => {
    if (await copyText(turnId)) toast.success("Copied message ID");
  };

  const timestampNode =
    showTimestamp && timestamp ? (
      <span
        data-slot="chat-action-timestamp"
        title={timestampTooltip || timestamp}
        className="px-1 text-micro text-muted-foreground-3 tabular-nums whitespace-nowrap"
      >
        {timestamp}
      </span>
    ) : null;

  return (
    <div
      data-slot="chat-message-actions"
      data-open={popupOpen ? "true" : undefined}
      className={cn(
        "z-10 shrink-0 items-center transition-opacity duration-150",
        // Mobile / touch: inline below the bubble only when tapped/focused
        "max-sm:hidden max-sm:mt-1 max-sm:group-data-[revealed=true]/chatmsg:flex max-sm:focus-within:flex max-sm:data-[open=true]:flex",
        // Desktop: attached to the bubble's top-right edge with a 4px hover bridge (pb-1),
        // never covering bubble text or overlapping the next message below.
        "sm:absolute sm:right-0 sm:bottom-full sm:flex sm:pb-1 sm:opacity-0 sm:pointer-events-none",
        "group-hover/chatmsg:opacity-100 group-hover/chatmsg:pointer-events-auto",
        "group-focus-within/chatmsg:opacity-100 group-focus-within/chatmsg:pointer-events-auto",
        "group-data-[revealed=true]/chatmsg:opacity-100 group-data-[revealed=true]/chatmsg:pointer-events-auto",
        "data-[open=true]:opacity-100 data-[open=true]:pointer-events-auto",
      )}
    >
      <div className="flex items-center gap-0.5 rounded-lg border-[0.5px] border-border-2 bg-popover/95 px-1 py-0.5 shadow-plate backdrop-blur-xs">
        {isMine && timestampNode}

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
              <SmilePlus aria-hidden="true" />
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
            <Reply aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent side="top">Reply</TooltipContent>
        </Tooltip>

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
            {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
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
              <Pencil aria-hidden="true" />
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
            <Ellipsis aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align={isMine ? "end" : "start"} className="w-44 flat-overlay">
            <DropdownMenuItem onClick={reply}>
              <Reply className="size-3.5" />
              Reply
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => void copyMessage()}>
              <Copy className="size-3.5" />
              Copy message
            </DropdownMenuItem>
            {!readOnly && isMine && onEdit ? (
              <DropdownMenuItem onClick={onEdit}>
                <Pencil className="size-3.5" />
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

        {!isMine && timestampNode}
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
    </div>
  );
}
