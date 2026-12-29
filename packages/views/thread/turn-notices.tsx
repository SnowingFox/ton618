import * as React from "react";
import type { Thread, TurnRecord } from "@ton618/core";
import { BypassPermissionNotice, isBypassPermissionError } from "./bypass-permission-notice";
import { cloudProblem, isCloudProblem } from "./cloud-problem";
import { CloudTurnNotice } from "./cloud-turn-notice";
import type { SetupEnvironmentView } from "./setup-environment-model";
import type { TurnSegment } from "./transcript-segments";
import { isMoneyStop } from "./money-stop-copy";
import { CheckoutFailedLine, TurnErrorCard, type TurnErrorFactsOfBlock } from "./turn-error-card";

export interface TurnNotices {
  /** What the turn itself shows when it failed without an error block. Its next step is in it. */
  turn?: React.JSX.Element;
  /** What an error block shows, null when a later one says the same. */
  block: (block: TurnErrorFactsOfBlock) => React.JSX.Element | null;
  /** Retry is in there, so none stands below. */
  hasRetry: boolean;
}

/**
 * What a failed turn says: a quiet line for Cloud (TON-425), except where credits or a cap stopped it, one for blocked
 * permissions (TON-535), the setup's line for a repository that couldn't be checked out, and a card for everything else (TON-618). One event is one of them, and only the
 * last carries actions.
 */
export function turnNotices({ turn, setupView, setupThread, setupFailedLive, segments, onRetry, canContinue, retrying, targetId, cwd }: {
  turn: TurnRecord;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
  /** The turn is still live, and its setup line says what failed. */
  setupFailedLive: boolean;
  segments: readonly Pick<TurnSegment, "errorBlocks">[];
  onRetry?: () => void;
  /** It is the thread's last turn and has ended. */
  canContinue: boolean;
  retrying: boolean;
  targetId?: string;
  cwd?: string;
}): TurnNotices {
  const errors: readonly TurnErrorFactsOfBlock[] = segments.flatMap((seg) => seg.errorBlocks);
  const ofTurn = turn.status === "failed" ? { code: turn.errorCode ?? "", message: turn.errorMessage ?? "" } : undefined;
  // An answer that didn't reach its chat is a second event: how to go on belongs to what stopped the turn.
  const last = errors.findLast((e) => e.code !== "answer_not_delivered") ?? errors.at(-1) ?? ofTurn;
  // Never the caller's "in the cloud": that is also true for a managed machine, which has its own card.
  const cloudTurn = Boolean(turn.sandboxRequestId || turn.sandboxStatus || turn.setupStatus || setupView?.cloud);
  const draw = (error: TurnErrorFactsOfBlock, final: boolean): React.JSX.Element | null => {
    const { code, message } = error;
    const retry = final ? onRetry : undefined;
    // The setup line of a live turn has said it already.
    if (setupFailedLive && (code === "checkout_failed" || isCloudProblem(code, cloudTurn) || (cloudTurn && isMoneyStop(code)))) return null;
    if (code === "checkout_failed") {
      return <CheckoutFailedLine message={message} setupView={setupView} setupThread={setupThread} />;
    }
    if (isCloudProblem(code, cloudTurn)) {
      return <CloudTurnNotice turn={turn} code={code} harnessLocked={setupView?.isSideThread} message={message || turn.errorMessage} onRetry={retry} canContinue={final && canContinue} retrying={retrying} />;
    }
    if (isBypassPermissionError(code, message)) {
      return <BypassPermissionNotice threadId={turn.threadId} turnId={turn.id} targetId={targetId} cwd={cwd} message={message} onRetry={retry} retrying={retrying} />;
    }
    return <TurnErrorCard turn={turn} error={error} current={final && canContinue} onRetry={retry} retrying={retrying} />;
  };
  const said = ({ code, message }: TurnErrorFactsOfBlock) =>
    `${code} ${isCloudProblem(code, cloudTurn) ? cloudProblem({ code, message: message || turn.errorMessage, modelKey: turn.modelKey }).text : message}`;
  return {
    turn: ofTurn && errors.length === 0 ? draw(ofTurn, true) ?? undefined : undefined,
    block: (block) => {
      const at = errors.findIndex((e) => e === block);
      return errors.slice(at + 1).some((e) => said(e) === said(block)) ? null : draw(block, block === last);
    },
    hasRetry: Boolean(ofTurn),
  };
}
