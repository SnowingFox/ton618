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
import { useApi, useComposerStore, type ChatBlock } from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
  IconButton,
  MenuItem,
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
  const api = useApi();
  const [copied, setCopied] = React.useState(false);
  const [reaction, setReaction] = React.useState<string | null>(null);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const canViewTrace = Boolean(blocks?.some((block) => block.kind === "tool_call"));

  React.useEffect(() => {
    let cancelled = false;
    void api.listTurnReactions(threadId, turnId).then((data) => {
      if (!cancelled) setReaction(data.viewerEmoji ?? null);
    }).catch(() => {
      // Reactions are supplementary. A failed read should not affect message actions.
    });
    return () => {
      cancelled = true;
    };
  }, [api, threadId, turnId]);

  const toggleReaction = (emoji: string) => {
    const next = reaction === emoji ? null : emoji;
    setReaction(next);
    void api.setTurnReaction(threadId, turnId, next).then((data) => {
      setReaction(data.viewerEmoji ?? null);
    }).catch(() => {
      setReaction(reaction);
      toast.error("Could not save reaction");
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
            render={<IconButton label="React to message" tooltip="React" size="icon-xs" />}
          >
            {reaction ? <span className="text-[12px] leading-none">{reaction}</span> : <SmilePlus className="size-3" />}
          </PopoverTrigger>
          <PopoverContent className="w-auto flex-row gap-1 p-1.5" align={isMine ? "end" : "start"}>
            {EMOJIS.map((emoji) => (
              <IconButton
                key={emoji}
                label={`React ${emoji}`}
                size="icon-xs"
                variant={reaction === emoji ? "secondary" : "ghost"}
                className="text-[13px]"
                onClick={() => toggleReaction(emoji)}
              >
                <span aria-hidden="true">{emoji}</span>
              </IconButton>
            ))}
          </PopoverContent>
        </Popover>
      </div>
      <div className="pointer-coarse:hidden">
        <IconButton label="Reply to message" tooltip="Reply" size="icon-xs" onClick={reply}>
          <MessageCircleReply className="size-3" />
        </IconButton>
      </div>
      <div className="pointer-coarse:hidden">
        <IconButton label="Copy message" tooltip="Copy" size="icon-xs" onClick={() => void copyMessage()}>
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </IconButton>
      </div>
      {!readOnly && isMine && onEdit ? (
        <div className="pointer-coarse:hidden">
          <IconButton label="Edit message" tooltip="Edit" size="icon-xs" onClick={onEdit}>
            <Pencil className="size-3" />
          </IconButton>
        </div>
      ) : null}
      <DropdownMenu>
        <DropdownMenuTrigger render={<IconButton label="More message actions" tooltip="More" size="icon-xs" />}>
          <Ellipsis className="size-3" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align={isMine ? "end" : "start"} className="w-44">
          <MenuItem leading={<MessageCircleReply className="size-3.5" />} onSelect={reply}>
            Reply
          </MenuItem>
          <MenuItem leading={<Copy className="size-3.5" />} onSelect={() => void copyMessage()}>
            Copy message
          </MenuItem>
          {EMOJIS.map((emoji) => (
            <MenuItem
              key={emoji}
              leading={<SmilePlus className="size-3.5" />}
              onSelect={() => toggleReaction(emoji)}
            >
              React {emoji}
            </MenuItem>
          ))}
          {!readOnly && isMine && onEdit ? (
            <MenuItem leading={<Pencil className="size-3.5" />} onSelect={onEdit}>
              Edit message
            </MenuItem>
          ) : null}
          <MenuItem leading={<Copy className="size-3.5" />} onSelect={() => void copyLink()}>
            Copy link
          </MenuItem>
          <MenuItem leading={<Hash className="size-3.5" />} onSelect={() => void copyId()}>
            Copy message ID
          </MenuItem>
          {canViewTrace ? (
            <MenuItem leading={<SmilePlus className="size-3.5" />} onSelect={() => setTraceOpen(true)}>
              View trace
            </MenuItem>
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
