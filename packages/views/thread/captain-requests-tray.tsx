import * as React from "react";
import {
  isSubmissionRefused, useSubmitIssueAnswers, useWorkspaceStore,
  type Issue, type IssueAnswerSubmission, type QuestionAnswers,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { IssueEntityChip } from "../entities";
import { dropForgottenDrafts, dropRequestDraft, readRequestDraft, saveRequestDraft } from "./captain-requests-drafts";
import {
  CAPTAIN_REQUESTS_LIMIT, answerItems, askIdOfKey, captainRequestsBlock, captainRequestsBlockId, keepStep,
  reconcileRequests, requestKey, settleAnswers, type CaptainRequest,
} from "./captain-requests-model";
import { forgetSubmission, startSubmission, unknownSubmissions } from "./captain-requests-submission";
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

const UNKNOWN_NOTE = "Your answers may not have been sent";
const HELD_NOTE = "The question was updated after you wrote this. Your text is only sent if you choose it again.";

/**
 * Every open request of the captain in the agent's question tray, submitted together (TON-387).
 * It stays mounted while hidden, so a submission still settles after someone closes it.
 */
export function CaptainRequestsTray({ captainId, requests, open, covered, onClose, onOpenIssue }: CaptainRequestsTrayProps): React.JSX.Element {
  const submitAnswers = useSubmitIssueAnswers();
  const isPhone = useIsPhone();
  const blockId = captainRequestsBlockId(captainId);
  const [flow] = useQuestionFlow(blockId);
  const [shown, setShown] = React.useState<readonly CaptainRequest[]>([]);
  const [notes, setNotes] = React.useState<Readonly<Record<string, string>>>({});
  const [sending, setSending] = React.useState(false);
  /** Sent, but nobody knows whether it arrived: the only thing to do is to send the same again. */
  const [unknown, setUnknown] = React.useState<IssueAnswerSubmission>();
  /** Decided by the last submission, though the list may not know yet. */
  const settled = React.useRef(new Set<string>());
  const problems = React.useRef<ReadonlySet<string>>(new Set());
  /** Submissions of this tab or an earlier page. One another open tab is just sending is not ours. */
  const ours = React.useRef<Set<string>>(null);
  const openNow = React.useRef(open);
  openNow.current = open;
  const block = React.useMemo(() => captainRequestsBlock(captainId, shown), [captainId, shown]);

  // Follow the list, but not while sending: live updates arrive before the reply says why.
  React.useLayoutEffect(() => {
    if (!requests || sending) return;
    if (!open) settled.current.clear();
    const isOpen = (key: string) => requests.some((r) => r.key === key);
    const still = requests.filter((r) => !settled.current.has(r.key));
    const current = questionFlowStore.get(blockId);
    const drafts = { ...current.drafts };
    // A question new to this tab starts with what was typed for exactly this ask before.
    for (const r of still) {
      const stored = drafts[r.key] || shown.some((s) => s.key === r.key) ? null : readRequestDraft(r.askId);
      if (stored) drafts[r.key] = stored;
    }
    const firstList = !ours.current;
    ours.current ??= new Set(unknownSubmissions(captainId).map((s) => s.id));
    const submissions = unknownSubmissions(captainId).filter((s) => ours.current?.has(s.id));
    const unsure = new Set(submissions.flatMap((s) => s.items.map((i) => requestKey(i.issueId, i.askId))));
    const next = reconcileRequests(drafts, shown, still, { onScreen: open, unsure });
    const moved = keepStep({ ...current, drafts: next.drafts }, shown, next.shown);
    const problem = next.shown.findIndex((r) => problems.current.has(r.issue.id));
    problems.current = new Set();
    questionFlowStore.set(blockId, problem >= 0 ? goToStep(moved, next.shown.map((r) => r.question), problem) : moved);
    setShown(next.shown);

    if (requests.length < CAPTAIN_REQUESTS_LIMIT) {
      for (const key of [...Object.keys(drafts), ...shown.map((r) => r.key)]) if (!isOpen(key)) dropRequestDraft(askIdOfKey(key));
      if (firstList) dropForgottenDrafts(captainId, new Set(requests.map((r) => r.askId)));
    }
    // Also when its questions are closed by now: only the server's answer says that the captain was told.
    setUnknown(submissions[0]);
    if (open && next.shown.length === 0) onClose();
    // `shown` is this effect's own result; the list, the tray and the reply are what it follows.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requests, open, sending, blockId]);

  async function send(submission: IssueAnswerSubmission, again: boolean) {
    const session = useWorkspaceStore.getState().scopeRevision;
    setSending(true);
    try {
      const results = await submitAnswers.mutateAsync(submission);
      forgetSubmission(captainId, submission.id);
      const out = settleAnswers(shown, results, questionFlowStore.get(blockId).drafts);
      for (const r of results) {
        if (r.status !== "sent" && r.status !== "taken") continue;
        settled.current.add(requestKey(r.issueId, r.askId));
        dropRequestDraft(r.askId);
      }
      for (const r of out.closed) settled.current.add(r.key);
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
      if (!again && isSubmissionRefused(error)) {
        forgetSubmission(captainId, submission.id);
        toast.error(error.message);
      } else if (!openNow.current) {
        toast.error(UNKNOWN_NOTE); // an open tray says it itself
      }
    } finally {
      setSending(false);
    }
  }

  function submit(answers: QuestionAnswers, skipped: string[]) {
    const items = answerItems(shown, { answers, skipped });
    if (items.length === 0 || sending) return;
    const submission = startSubmission(captainId, items);
    ours.current?.add(submission.id);
    void send(submission, false);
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
      onDraftChange={(key, draft, before) => saveRequestDraft(captainId, askIdOfKey(key), draft, before)}
      onSubmit={(answers, _none, skipped) => submit(answers, skipped)}
      readOnly={Boolean(unknown)}
      readOnlyNotice={UNKNOWN_NOTE}
      readOnlyAction={unknown && { label: sending ? "Sending…" : "Send again", onAction: () => void send(unknown, true) }}
    />
  );
}
