import * as React from "react";
import {
  Check,
  Copy,
  Ellipsis,
  Hash,
  MessageCircleReply,
  Pencil,
  SmilePlus,
} from "lucide-react";
import { useComposerStore, useSetTurnReaction, useTurnReactions, type ChatBlock } from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  copyText,
  toast,
} from "@ton618/ui";
import { ChatTraceDialog } from "./chat-trace-dialog";

const EMOJIS = ["👍", "❤️", "🎉", "👀", "✅", "😂"] as const;

export interface ChatMessageActionsProps {
  threadId: string;
  turnId: string;
  text: string;
  isMine?: boolean;
  readOnly?: boolean;
  onEdit?: () => void;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
}

/** Capy-style hover actions shared by human chat bubbles. */
export function ChatMessageActions({
  threadId,
  turnId,
  text,
  isMine = false,
  readOnly = false,
  onEdit,
  blocks,
  captainName,
  timestamp,
}: ChatMessageActionsProps): React.JSX.Element {
  const restoreDraft = useComposerStore((state) => state.restoreDraft);
  const reactionsQuery = useTurnReactions(threadId, turnId);
  const reactionMutation = useSetTurnReaction();
  const [copied, setCopied] = React.useState(false);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const canViewTrace = Boolean(blocks?.some((block) => block.kind === "tool_call"));
  const reaction = reactionsQuery.data?.viewerEmoji ?? null;

  const toggleReaction = (emoji: string) => {
    const next = reaction === emoji ? null : emoji;
    reactionMutation.mutate({ threadId, turnId, emoji: next }, {
      onError: () => toast.error("Could not save reaction"),
    });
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

  return (
    <div
      data-slot="chat-message-actions"
      className={`absolute top-0 z-10 flex items-center gap-0.5 opacity-0 transition-opacity duration-150 group-hover/chatmsg:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100 ${
        isMine ? "right-full flex-row-reverse pr-1" : "left-full flex-row pl-1"
      }`}
    >
      <div className="pointer-coarse:hidden">
        <Popover>
          <PopoverTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="React to message"
                title="React"
              />
            }
          >
            {reaction ? <span className="text-[12px] leading-none">{reaction}</span> : <SmilePlus className="size-3" />}
          </PopoverTrigger>
          <PopoverContent className="w-auto flex-row gap-1 p-1.5" align={isMine ? "end" : "start"}>
            {EMOJIS.map((emoji) => (
              <Button
                key={emoji}
                type="button"
                aria-label={`React ${emoji}`}
                size="icon-xs"
                variant={reaction === emoji ? "secondary" : "ghost"}
                className="text-[13px]"
                onClick={() => toggleReaction(emoji)}
              >
                <span aria-hidden="true">{emoji}</span>
              </Button>
            ))}
          </PopoverContent>
        </Popover>
      </div>
      <div className="pointer-coarse:hidden">
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Reply to message"
          title="Reply"
          onClick={reply}
        >
          <MessageCircleReply className="size-3" />
        </Button>
      </div>
      <div className="pointer-coarse:hidden">
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Copy message"
          title="Copy"
          onClick={() => void copyMessage()}
        >
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </Button>
      </div>
      {!readOnly && isMine && onEdit ? (
        <div className="pointer-coarse:hidden">
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Edit message"
            title="Edit"
            onClick={onEdit}
          >
            <Pencil className="size-3" />
          </Button>
        </div>
      ) : null}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="More message actions"
              title="More"
            />
          }
        >
          <Ellipsis className="size-3" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align={isMine ? "end" : "start"} className="w-44">
          <DropdownMenuItem onClick={reply}>
            <MessageCircleReply className="size-3.5" />
            Reply
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => void copyMessage()}>
            <Copy className="size-3.5" />
            Copy message
          </DropdownMenuItem>
          {EMOJIS.map((emoji) => (
            <DropdownMenuItem
              key={emoji}
              onClick={() => toggleReaction(emoji)}
            >
              <SmilePlus className="size-3.5" />
              React {emoji}
            </DropdownMenuItem>
          ))}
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
              <SmilePlus className="size-3.5" />
              View trace
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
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
