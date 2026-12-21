import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { TranscriptStepList } from "./transcript-steps";

/**
 * The expanded Working disclosure of a running chat turn (TON-335): the same chronological
 * step trace the transcript shows for live turns ("Ran 4 commands >", the agent's narration
 * in between, "Explored 1 file, ran 2 commands >"), each group collapsible on its own. It reuses
 * `TranscriptStepList`, so grouping, live rows and memoized rows match the transcript exactly.
 */
export function ChatWorkingTrace({
  threadId,
  cwd,
  blocks,
  onOpenDiff,
  onUrlClick,
  onFileClick,
}: {
  threadId: string;
  cwd?: string;
  blocks: readonly ChatBlock[];
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}): React.JSX.Element {
  return (
    <div data-slot="chat-working-trace" className="flex flex-col gap-1 text-[12.5px]">
      <TranscriptStepList
        threadId={threadId}
        cwd={cwd}
        turnActive
        liveTail
        blocks={blocks}
        onOpenDiff={onOpenDiff}
        onUrlClick={onUrlClick}
        onFileClick={onFileClick}
      />
    </div>
  );
}
