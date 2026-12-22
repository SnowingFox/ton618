import * as React from "react";
import {
  useAnswerIssueAsk,
  type Issue,
  type IssueAsk,
  type QuestionAnswers,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { QuestionCard } from "../../thread/question-card";
import { formatAnswer, getQuestions, questionFlowStore } from "../../thread/question-model";
import type { ActivityEntry } from "../issue-model";
import { ActorAvatar, IssueStatusIcon } from "../issue-primitives";
import {
  ActorName,
  actorThreadId,
  resolveActor,
  type ActorResolver,
} from "./issue-activity-actor";
import {
  answeredEventToQuestionBlock,
  extractAnswerFromQuestionAnswers,
  issueAskToQuestionBlock,
} from "./issue-ask-model";

export interface IssueAskCardProps {
  issue: Issue;
  ask: IssueAsk;
  /** False for read-only viewers who cannot edit the issue. */
  canAnswer?: boolean;
  className?: string;
}

/**
 * Quiet card at the top of issue detail (below the title chips) showing the
 * active "Needs you" ask with one-click option rows and optional free-text
 * input, reusing the thread `QuestionCard` / `QuestionTray` components as-is.
 * Skip gives up on the question: the issue goes back to its earlier status and
 * the asker is told to decide by itself, so only the button does it, never Esc.
 */
export function IssueAskCard({
  issue,
  ask,
  canAnswer = true,
  className,
}: IssueAskCardProps): React.JSX.Element {
  const answerAsk = useAnswerIssueAsk();
  const block = React.useMemo(() => issueAskToQuestionBlock(ask), [ask]);

  const handleSubmit = React.useCallback(
    (answers: QuestionAnswers, skipped: boolean) => {
      if (!canAnswer || !ask.id || answerAsk.isPending) return;
      const answer = skipped ? "" : extractAnswerFromQuestionAnswers(answers);
      if (!skipped && !answer) return;
      answerAsk.mutate(
        {
          idOrCode: issue.id,
          input: skipped ? { askId: ask.id, skipped: true } : { askId: ask.id, answer },
        },
        {
          onSuccess: () => {
            questionFlowStore.clear(block.questionId);
          },
          onError: (err) => {
            toast.error(err.message || (skipped ? "Couldn't skip the question" : "Couldn't submit answer"));
          },
        },
      );
    },
    [answerAsk, ask.id, block.questionId, canAnswer, issue.id],
  );

  const metaParts: string[] = [];
  if (ask.askedByName?.trim()) metaParts.push(ask.askedByName.trim());
  if (ask.createdAt) metaParts.push(formatRelativeTimeAgo(ask.createdAt));
  if (ask.legacy) metaParts.push("from latest comment");

  const headerExtra =
    metaParts.length > 0 ? (
      <span className="shrink-0 truncate text-[11.5px] text-muted-foreground-3 tabular-nums">
        {metaParts.join(" · ")}
      </span>
    ) : undefined;

  return (
    <div data-slot="issue-ask-card" className={className}>
      <QuestionCard
        block={block}
        onSubmit={handleSubmit}
        submitting={answerAsk.isPending}
        allowSkip="button"
        autoFocus={false}
        readOnly={!canAnswer || !ask.id}
        readOnlyNotice={ask.id ? "Ask the owner for edit access to answer." : "Refresh this issue to load the current question."}
        headerIcon={<IssueStatusIcon status="needs_you" size={13} />}
        headerExtra={headerExtra}
      />
    </div>
  );
}

/**
 * Activity timeline row for an answered or skipped issue ask, reusing the resolved half
 * of `QuestionCard` (`ResolvedQuestionPill`).
 */
export function AnsweredAskActivityRow({
  entry,
  resolver,
}: {
  entry: Extract<ActivityEntry, { kind: "answered" }>;
  resolver: ActorResolver;
}): React.JSX.Element {
  const who = resolveActor(entry.actor, resolver);
  const block = React.useMemo(() => answeredEventToQuestionBlock(entry.event), [entry.event]);
  const question = block ? getQuestions(block)[0] : undefined;
  const answerText = block && question ? formatAnswer(question, block.answers?.[question.id]) : "";
  const relativeTime = formatRelativeTimeAgo(entry.createdAt);
  const absoluteTime = entry.createdAt ? new Date(entry.createdAt).toLocaleString() : undefined;

  return (
    <li data-slot="activity-answered-row" className="my-0.5">
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-1.5 text-caption leading-4">
          <ActorAvatar
            kind={entry.actor.kind}
            name={who.name}
            bot={who.bot}
            threadCode={who.threadCode}
            threadId={who.thread ? actorThreadId(who.thread) : undefined}
            threadStatus={who.thread?.status}
            size={16}
          />
          <ActorName who={who} className="text-foreground" />
          <span className="shrink-0 text-muted-foreground-2">{block?.status === "skipped" ? "skipped" : "answered"}</span>
          <span
            title={absoluteTime}
            className="shrink-0 whitespace-nowrap text-muted-foreground-3 tabular-nums"
          >
            {relativeTime}
          </span>
        </div>
        {question && (
          <div className="flex flex-col gap-1 border-l border-border-2 pl-2.5 text-caption">
            <p className="leading-snug break-words text-muted-foreground-2">{question.prompt}</p>
            {answerText && (
              <p className="leading-snug font-medium break-words text-foreground">{answerText}</p>
            )}
          </div>
        )}
      </div>
    </li>
  );
}
