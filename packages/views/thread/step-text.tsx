import * as React from "react";
import type { TextBlock } from "@ton618/core";
import { StreamingMarkdown } from "@ton618/ui";
import { CHAT_TEXT_CLASS, useChatRoom } from "../workstreams/chat-presentation";

/** What the agent says between two steps. In a chat it reads like the answer, in the same size (TON-620). */
export function StepText({ block, live, onUrlClick, onFileClick }: {
  block: TextBlock;
  live: boolean;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}): React.JSX.Element {
  const chat = useChatRoom() !== null;
  return (
    <div data-slot="step-text" className={chat ? "py-0.5" : "conversation-text py-0.5 text-[13.5px] leading-[1.62] text-foreground"}>
      <StreamingMarkdown
        content={block.content}
        isStreaming={live && Boolean(block.streaming)}
        mode="minimal"
        className={chat ? CHAT_TEXT_CLASS : undefined}
        onUrlClick={onUrlClick}
        onFileClick={onFileClick}
      />
    </div>
  );
}
