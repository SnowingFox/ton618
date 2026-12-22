import * as React from "react";
import { useSubmitIssueAnswers, useWorkspaceStore, type Issue, type QuestionAnswers } from "@ton618/core";
import { toast } from "@ton618/ui";
import { IssueEntityChip } from "../entities";
import { restoreRequestFlow } from "./captain-requests-drafts";
import {
  answerItems, captainRequestsBlock, captainRequestsBlockId, keepStep, reconcileRequests, settleAnswers,
  type CaptainRequest,
} from "./captain-requests-model";
import { goToStep, questionFlowStore, useQuestionFlow, type QuestionLike } from "./question-model";
import { QuestionTray } from "./question-tray";
import { useIsPhone } from "./question-tray-parts";

export interface CaptainRequestsTrayProps {
  captainId: string;
  /** Undefined until the list is loaded. */
  requests: readonly CaptainRequest[] | undefined;
  open: boolean;
  /** Another tray (an approval, the captain's own question) is in front. */
  covered: boolean;
  onClose: () => void;
  onOpenIssue: (issue: Issue) => void;
}

const HELD_NOTE = "The question was updated after you wrote this. Your text is only sent if you choose it again.";

/**
 * Every open request of the captain in the agent's question tray, submitted together (TON-387).
 * It stays mounted while hidden, so a submission still settles after someone closes it.
 */
export function CaptainRequestsTray({ captainId, requests, open, covered, onClose, onOpenIssue }: CaptainRequestsTrayProps): React.JSX.Element {
  const submission = useSubmitIssueAnswers();
  const isPhone = useIsPhone();
  const blockId = captainRequestsBlockId(captainId);
  const [flow] = useQuestionFlow(blockId);
  const [shown, setShown] = React.useState<readonly CaptainRequest[]>([]);
  const [notes, setNotes] = React.useState<Readonly<Record<string, string>>>({});
  const [sending, setSending] = React.useState(false);
  /** Decided by the last submission, though the list may not know yet. */
  const settled = React.useRef(new Set<string>());
  const unsure = React.useRef(new Set<string>());
  const problems = React.useRef<ReadonlySet<string>>(new Set());
  const block = React.useMemo(() => captainRequestsBlock(captainId, shown), [captainId, shown]);

  React.useLayoutEffect(() => restoreRequestFlow(captainId), [captainId]);

  // Follow the list, but not while sending: live updates arrive before the reply says why.
  React.useLayoutEffect(() => {
    if (!requests || sending) return;
    if (!open) settled.current.clear();
    const current = questionFlowStore.get(blockId);
    const still = requests.filter((r) => !settled.current.has(r.key));
    const next = reconcileRequests(current.drafts, shown, still, { onScreen: open, unsure: unsure.current });
    const moved = keepStep({ ...current, drafts: next.drafts }, shown, next.shown);
    const problem = next.shown.findIndex((r) => problems.current.has(r.issue.id));
    problems.current = new Set();
    questionFlowStore.set(blockId, problem >= 0 ? goToStep(moved, next.shown.map((r) => r.question), problem) : moved);
    setShown(next.shown);
    if (open && next.shown.length === 0) onClose();
    // `shown` is this effect's own result; the list, the tray and the reply are what it follows.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requests, open, sending, blockId]);

  async function submit(answers: QuestionAnswers, skipped: string[]) {
    const items = answerItems(shown, { answers, skipped });
    if (items.length === 0 || sending) return;
    const session = useWorkspaceStore.getState().scopeRevision;
    setSending(true);
    try {
      const results = await submission.mutateAsync(items);
      const out = settleAnswers(shown, results, questionFlowStore.get(blockId).drafts);
      for (const r of shown) {
        if (!out.drafts[r.key] && items.some((i) => i.issueId === r.issue.id)) settled.current.add(r.key);
      }
      for (const r of out.closed) settled.current.add(r.key);
      unsure.current.clear();
      problems.current = out.problems;
      setNotes(out.notes);
      setShown(shown.filter((r) => !settled.current.has(r.key)).concat(out.closed));
      if (out.problems.size > 0) {
        questionFlowStore.set(blockId, (prev) => ({ ...prev, drafts: out.drafts }));
      } else {
        questionFlowStore.set(blockId, { step: 0, reached: 0, drafts: out.drafts });
        onClose();
      }
    } catch (error) {
      if (useWorkspaceStore.getState().scopeRevision !== session) return; // signed out or switched
      for (const r of shown) if (items.some((i) => i.issueId === r.issue.id)) unsure.current.add(r.key);
      toast.error(error instanceof Error ? error.message : "Couldn't send your answers");
    } finally {
      setSending(false);
    }
  }

  function meta(question: QuestionLike) {
    const request = shown.find((r) => r.key === question.id);
    if (!request) return null;
    const { issue } = request;
    const note = request.note ?? notes[request.key] ?? (flow.drafts[request.key]?.held ? HELD_NOTE : undefined);
    return (
      <>
        <div className="flex min-w-0 items-center gap-1 text-[12px] text-muted-foreground-2">
          <IssueEntityChip
            issue={issue}
            // Every issue here needs you, so its status glyph would say nothing.
            className="mx-0 -ml-1 [&>svg]:hidden"
            onSelectIssue={(it) => {
              // On a phone the tray is a sheet over everything, the issue included.
              if (isPhone) onClose();
              onOpenIssue(it);
            }}
          />
          {question.prompt !== issue.title && <span className="truncate">{issue.title}</span>}
        </div>
        {note && <p role="status" className="text-[12px] leading-snug text-foreground">{note}</p>}
      </>
    );
  }

  return (
    <QuestionTray
      block={block}
      minimized={!open || covered}
      onMinimizedChange={onClose}
      optional
      allowSkip="button"
      questionMeta={meta}
      submitting={sending}
      onSubmit={(answers, _none, skipped) => void submit(answers, skipped)}
    />
  );
}
