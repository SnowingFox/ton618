import * as React from "react";
import { Check, ChevronDown, Copy } from "lucide-react";
import type { SubagentMessage } from "@ton618/core";
import { Pressable, StreamingMarkdown, cn, copyText } from "@ton618/ui";
import { formatShortTime } from "./subagent-pane-overview";
import { getPromptPreview } from "./subagent-view-model";

/** A message sent to (right) or by (left) the subagent, inline in its timeline. */
export function SubagentMessageBubble({
  message,
  onUrlClick,
}: {
  message: SubagentMessage;
  onUrlClick: (url: string) => void;
}): React.JSX.Element {
  const incoming = message.direction === "to_subagent";
  const label = incoming
    ? message.kind === "prompt"
      ? "Prompt"
      : "Message from main agent"
    : message.kind === "notification"
      ? "Notification"
      : message.kind === "result"
        ? "Reported back"
        : "Message to main agent";
  const time = formatShortTime(message.ts);
  return (
    <div
      data-slot="subagent-message"
      data-direction={message.direction}
      className={cn("flex flex-col gap-1", incoming ? "items-end" : "items-start")}
    >
      <span className="flex items-center gap-1.5 px-1 text-[11px] text-muted-foreground-3">
        <span className="font-medium text-muted-foreground-2">{label}</span>
        {time && <span className="tabular-nums">{time}</span>}
      </span>
      <div
        className={cn(
          "max-w-[88%] rounded-xl px-3 py-2 text-[12.5px] leading-[1.55] text-foreground",
          incoming ? "bg-secondary/75" : "border-[0.5px] border-border-1 bg-card",
        )}
      >
        <StreamingMarkdown
          content={message.text}
          isStreaming={false}
          mode="full"
          onUrlClick={onUrlClick}
          className="text-[12.5px] leading-[1.55]"
        />
      </div>
    </div>
  );
}

/** Expandable subagent prompt card with hover copy action. */
export function SubagentPromptCard({
  prompt,
  shortTime,
}: {
  prompt: string;
  shortTime: string;
}): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const promptPreview = getPromptPreview(prompt);

  const handleCopy = async () => {
    if (!prompt) return;
    if (await copyText(prompt)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  return (
    <div data-slot="subagent-prompt" className="group/subprompt flex flex-col gap-1">
      <div className="flex items-center gap-1.5 text-[11.5px] text-muted-foreground-3">
        <span className="font-medium text-muted-foreground-2">Prompt</span>
        {shortTime && <span className="tabular-nums">{shortTime}</span>}
        <span className="flex-1" />
        <Pressable
          type="button"
          onClick={handleCopy}
          aria-label="Copy prompt"
          title="Copy prompt"
          className="inline-flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 opacity-0 transition-[opacity,color] group-hover/subprompt:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
        >
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </Pressable>
      </div>
      <div className="rounded-2xl bg-secondary/75 px-4 py-3 text-[13.5px] leading-[1.6] text-foreground">
        <div className="whitespace-pre-wrap break-words">
          {expanded ? prompt : promptPreview.preview}
        </div>
        {promptPreview.truncated && (
          <Pressable
            type="button"
            onClick={() => setExpanded((v) => !v)}
            aria-expanded={expanded}
            className="mt-1 inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <span>{expanded ? "Show less" : "Show full prompt"}</span>
            <ChevronDown
              className={cn(
                "size-3 transition-transform duration-150",
                expanded && "rotate-180",
              )}
            />
          </Pressable>
        )}
      </div>
    </div>
  );
}

/** Final settled markdown response card for a subagent conversation. */
export function SubagentResultCard({
  finalResponse,
  completedAt,
  animateRiseIn,
  onUrlClick,
  onFileClick,
}: {
  finalResponse: string;
  completedAt?: string;
  animateRiseIn: boolean;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string) => void;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);

  const handleCopy = async () => {
    if (!finalResponse) return;
    if (await copyText(finalResponse)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  return (
    <div
      data-slot="subagent-result"
      className={cn(
        "group/subres flex flex-col gap-1",
        animateRiseIn && "glass-rise-in",
      )}
    >
      <span className="px-1 text-[11.5px] font-medium text-muted-foreground-2">
        Result
      </span>
      <div className="px-1">
        <StreamingMarkdown
          content={finalResponse}
          isStreaming={false}
          mode="full"
          onUrlClick={onUrlClick}
          onFileClick={onFileClick}
          className="text-[13px] leading-[1.62] text-foreground"
        />
      </div>
      <div className="flex h-6 items-center gap-1 px-1 text-[11.5px] text-muted-foreground-3">
        <Pressable
          type="button"
          onClick={handleCopy}
          aria-label="Copy subagent response"
          title="Copy response"
          className="-ml-1 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
        >
          {copied ? (
            <Check className="size-[13px]" />
          ) : (
            <Copy className="size-[13px]" />
          )}
        </Pressable>
        {formatShortTime(completedAt) && (
          <span className="tabular-nums">{formatShortTime(completedAt)}</span>
        )}
      </div>
    </div>
  );
}
