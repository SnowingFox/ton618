import * as React from "react";
import type { QuestionAnswers, QuestionBlock } from "@ton618/core";
import { QuestionTray, ResolvedQuestionPill } from "./question-tray";

export interface QuestionCardProps {
  threadId?: string;
  block: QuestionBlock;
  harness?: string;
  onSubmit?: (answers: QuestionAnswers, skipped: boolean) => void;
  submitting?: boolean;
  allowSkip?: boolean | "button";
  autoFocus?: boolean;
  readOnly?: boolean;
  readOnlyNotice?: string;
  headerIcon?: React.ReactNode;
  headerExtra?: React.ReactNode;
  /** Extra content under the options while pending (see `QuestionTray`). */
  children?: React.ReactNode;
  className?: string;
}

/**
 * Inline (non-floating) question card: the same stepper as the dock tray while
 * pending, the compact "Asked: … → …" row once resolved. For embedding where
 * the dock isn't visible, e.g. the subagent side view or an issue detail ask.
 */
export function QuestionCard({
  threadId,
  block,
  harness,
  onSubmit,
  submitting,
  allowSkip,
  autoFocus,
  readOnly,
  readOnlyNotice,
  headerIcon,
  headerExtra,
  children,
  className,
}: QuestionCardProps): React.JSX.Element | null {
  if (block.status === "pending") {
    return (
      <QuestionTray
        threadId={threadId}
        block={block}
        harness={harness}
        variant="inline"
        onSubmit={onSubmit}
        submitting={submitting}
        allowSkip={allowSkip}
        autoFocus={autoFocus}
        readOnly={readOnly}
        readOnlyNotice={readOnlyNotice}
        headerIcon={headerIcon}
        headerExtra={headerExtra}
        className={className}
      >
        {children}
      </QuestionTray>
    );
  }
  return <ResolvedQuestionPill block={block} />;
}
