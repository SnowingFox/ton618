import * as React from "react";
import type { QuestionBlock } from "@galaxia/core";
import { QuestionTray, ResolvedQuestionPill } from "./question-tray";

export interface QuestionCardProps {
  threadId: string;
  block: QuestionBlock;
  harness?: string;
  className?: string;
}

/**
 * Inline (non-floating) question card: the same stepper as the dock tray while
 * pending, the compact "Asked: … → …" row once resolved. For embedding where
 * the dock isn't visible, e.g. the subagent side view.
 */
export function QuestionCard({
  threadId,
  block,
  harness,
  className,
}: QuestionCardProps): React.JSX.Element | null {
  if (block.status === "pending") {
    return (
      <QuestionTray
        threadId={threadId}
        block={block}
        harness={harness}
        variant="inline"
        className={className}
      />
    );
  }
  return <ResolvedQuestionPill block={block} />;
}
