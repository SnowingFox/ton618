import * as React from "react";
import { useThread, type ErrorBlock, type TurnRecord } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";
import { FundingSheet } from "../billing/funding-sheet";
import { sandboxesPath } from "../cloud/cloud-model";
import { openModelPicker } from "../model-picker/model-picker";
import { useOptionalNavigation } from "../navigation";
import { cloudProblem, isCloudProblem, type CloudFix } from "./cloud-problem";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";
import type { TurnSegment } from "./transcript-segments";

/** Turns whose fix was opened. Their next step is Retry, also after a trip to another page. */
const opened = new Set<string>();

export interface CloudNotices {
  /** The turn's own line, with its Retry in it. Missing when something else stopped the turn. */
  turn?: React.JSX.Element;
  /** What an error block shows: its line, null when a later one says the same, undefined when it isn't about Cloud. */
  block: (block: Pick<ErrorBlock, "code" | "message">) => React.JSX.Element | null | undefined;
}

/** The lines in place of a turn's Cloud errors. One event is one line, and only the last carries Retry. */
export function cloudNotices({ turn, setupView, setupFailedLive, segments, onRetry, retrying }: {
  turn: TurnRecord;
  setupView?: Pick<SetupEnvironmentView, "isSideThread" | "cloud"> | null;
  /** The turn is still live, and its setup line says what failed. */
  setupFailedLive: boolean;
  segments: readonly Pick<TurnSegment, "errorBlocks">[];
  onRetry?: () => void;
  retrying: boolean;
}): CloudNotices {
  const errors = segments.flatMap((seg) => seg.errorBlocks);
  const last = errors.at(-1) ?? (turn.status === "failed" ? { code: turn.errorCode, message: turn.errorMessage } : undefined);
  // Never the caller's "in the cloud": that is also true for a managed machine, which has its own card.
  const cloudTurn = Boolean(turn.sandboxRequestId || turn.sandboxStatus || turn.setupStatus || setupView?.cloud);
  const line = (code: string | undefined, message: string | undefined, final: boolean) =>
    !setupFailedLive && isCloudProblem(code, cloudTurn) ? (
      <CloudTurnNotice turn={turn} code={code} harnessLocked={setupView?.isSideThread} message={message ?? turn.errorMessage} onRetry={final ? onRetry : undefined} retrying={retrying} />
    ) : undefined;
  const said = (e: Pick<ErrorBlock, "code" | "message">) =>
    `${e.code} ${cloudProblem({ code: e.code ?? "", message: e.message ?? turn.errorMessage, modelKey: turn.modelKey }).text}`;
  return {
    turn: line(last?.code, last?.message, true),
    block: (block) => {
      const at = errors.findIndex((e) => e === block);
      const notice = line(block.code, block.message, block === last);
      return notice && errors.slice(at + 1).some((e) => said(e) === said(block)) ? null : notice;
    },
  };
}

/** The one line of something in Cloud that stopped a turn, or never let it start. */
function CloudTurnNotice({ turn, code, message, harnessLocked, onRetry, retrying }: {
  turn: Pick<TurnRecord, "id" | "threadId" | "modelKey" | "sandboxRequestId" | "sandboxStatus">;
  code: string;
  message?: string;
  /** A side thread runs with its parent's harness. */
  harnessLocked?: boolean;
  /** Only when the turn can be sent again. */
  onRetry?: () => void;
  retrying: boolean;
}): React.JSX.Element {
  // The setup kept on a turn doesn't know whose thread it is. The page already holds the thread.
  const sideThread = Boolean(useThread(turn.threadId, { enabled: false }).data?.thread.parentThreadId);
  const problem = cloudProblem({
    code,
    message,
    modelKey: turn.modelKey,
    requestId: turn.sandboxRequestId ?? turn.sandboxStatus?.requestId,
  });
  return (
    <Notice
      data-code={code}
      tone={problem.tone}
      details={problem.details}
      live={Boolean(onRetry)}
      action={<FixAction turnId={turn.id} fix={(harnessLocked || sideThread) && problem.fix === "switch_harness" ? "retry" : problem.fix} onRetry={onRetry} retrying={retrying} />}
    >
      {problem.text}
    </Notice>
  );
}

const LINKS: Partial<Record<CloudFix, { label: string; href: string }>> = {
  add_key: { label: "Add an API key", href: "/settings/models" },
  show_sandboxes: { label: "Show sandboxes", href: sandboxesPath() },
};

/** The one next step: the fix first, and Retry once it was opened. */
function FixAction({ turnId, fix, onRetry, retrying }: {
  turnId: string;
  fix: CloudFix;
  onRetry?: () => void;
  retrying: boolean;
}): React.JSX.Element | null {
  const nav = useOptionalNavigation();
  const readOnly = useThreadReadOnly();
  const [wasOpened, setWasOpened] = React.useState(() => opened.has(turnId));
  const [funding, setFunding] = React.useState(false);
  if (readOnly) return null;
  const done = () => {
    opened.add(turnId);
    setWasOpened(true);
  };
  const retry = onRetry ? (
    <NoticeAction onClick={onRetry} disabled={retrying}>{retrying ? "Retrying" : "Retry"}</NoticeAction>
  ) : null;
  if (fix === "retry" || (wasOpened && retry && !funding)) return retry;
  if (fix === "switch_harness") {
    return <NoticeAction onClick={() => { openModelPicker(); done(); }}>Switch harness</NoticeAction>;
  }
  if (fix === "add_credits") {
    return (
      <>
        <NoticeAction onClick={() => setFunding(true)}>Add credits</NoticeAction>
        <FundingSheet open={funding} onOpenChange={(open) => { setFunding(open); if (!open) done(); }} needs={["machine"]} />
      </>
    );
  }
  const link = LINKS[fix];
  return link && nav ? <NoticeAction onClick={() => { done(); nav.push(link.href); }}>{link.label}</NoticeAction> : retry;
}
