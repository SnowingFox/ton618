import * as React from "react";
import { CollapsibleStep, StreamingMarkdown } from "@ton618/ui";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { useKeptAbove } from "./chat-row-rhythm";

/**
 * "N earlier updates": what the captain wrote for its crew since the message above (TON-357). It stays out of
 * the chat, and this line above the next message opens it. No line while the captain is still at it, so
 * routine work never moves the chat.
 */
export function EarlierUpdates({ prevTurnId, onUrlClick, onFileClick }: {
  prevTurnId: string | undefined;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string, opts?: { isDir?: boolean }) => void;
}): React.JSX.Element | null {
  const updates = useKeptAbove(prevTurnId);
  if (updates.length === 0) return null;
  return (
    <div data-slot="earlier-updates" className="pt-2 pb-1 pl-8">
      <CollapsibleStep
        tone="tertiary"
        action={<span className="text-[12px] font-normal tabular-nums">{updates.length === 1 ? "1 earlier update" : `${updates.length} earlier updates`}</span>}
      >
        <ol className="flex flex-col gap-2.5">
          {updates.map((b) => (
            <li key={b.id} className="min-w-0">
              {b.createdAt && (
                <time dateTime={b.createdAt} title={formatChatTimeFull(b.createdAt)} className="text-[10.5px] text-muted-foreground-3 tabular-nums">
                  {formatChatTime(b.createdAt)}
                </time>
              )}
              <StreamingMarkdown
                content={b.kind === "text" ? b.content : ""}
                isStreaming={false}
                mode="minimal"
                onUrlClick={onUrlClick}
                onFileClick={onFileClick}
                className="text-[12.5px] leading-[1.55] text-muted-foreground-1 [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
              />
            </li>
          ))}
        </ol>
      </CollapsibleStep>
    </div>
  );
}
