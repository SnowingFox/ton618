import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { Collapse, MOTION_MS, usePresence } from "@ton618/ui";
import { ChatWorkingSummary } from "./chat-working-summary";

interface SummaryProps {
  threadId: string;
  cwd?: string;
  startedAtMs?: number;
  segments: readonly { workBlocks: readonly ChatBlock[] }[];
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}

/** Keeps a node rendered for a short exit, folding its height (the shared `.ton-collapse`). */
export function PresenceCollapse({ children }: { children: React.ReactNode | null }): React.JSX.Element | null {
  const { value, leaving } = usePresence(children, MOTION_MS.base);
  if (!value) return null;
  return (
    <Collapse open={!leaving} data-slot="chat-working-presence" data-leaving={leaving || undefined}>
      {value}
    </Collapse>
  );
}

/**
 * Hands the live line over to the reply (TON-335): when Working goes away it fades and folds its
 * height (instant under reduced motion) while the reply bubble rises in above it, so the turn
 * glides into its answer instead of jumping or showing both.
 */
export function ChatWorkingPresence({ show, summary }: { show: boolean; summary: SummaryProps }): React.JSX.Element | null {
  const { segments, ...rest } = summary;
  const blocks = React.useMemo(() => segments.flatMap((segment) => segment.workBlocks), [segments]);
  return <PresenceCollapse>{show ? <ChatWorkingSummary {...rest} blocks={blocks} /> : null}</PresenceCollapse>;
}
