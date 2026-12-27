import * as React from "react";
import type { ErrorBlock, TurnRecord } from "@ton618/core";
import { BypassPermissionNotice, isBypassPermissionError } from "./bypass-permission-notice";
import { cloudProblem, isCloudProblem } from "./cloud-problem";
import { CloudTurnNotice } from "./cloud-turn-notice";
import { RouteErrorNotice } from "./route-error-notice";
import type { SetupEnvironmentView } from "./setup-environment-model";
import type { TurnSegment } from "./transcript-segments";

export interface TurnNotices {
  /** The turn's own line, with its next step in it. Missing when what stopped the turn has its Retry below. */
  turn?: React.JSX.Element;
  /** What an error block shows: its line, null when a later one says the same, undefined when it has no line here. */
  block: (block: Pick<ErrorBlock, "code" | "message">) => React.JSX.Element | null | undefined;
}

/**
 * The lines whose one action sends the turn again, or goes on with it: Cloud (TON-425), a computer that went offline and
 * blocked permissions (TON-535). One event is one line, and only the last carries the action.
 */
export function turnNotices({ turn, setupView, setupFailedLive, segments, onRetry, canContinue, retrying, targetId, cwd }: {
  turn: TurnRecord;
  setupView?: Pick<SetupEnvironmentView, "isSideThread" | "cloud"> | null;
  /** The turn is still live, and its setup line says what failed. */
  setupFailedLive: boolean;
  segments: readonly Pick<TurnSegment, "errorBlocks" | "steerAfter">[];
  onRetry?: () => void;
  /** It is the thread's last turn and has ended. */
  canContinue: boolean;
  retrying: boolean;
  targetId?: string;
  cwd?: string;
}): TurnNotices {
  const errors = segments.flatMap((seg) => seg.errorBlocks);
  const last = errors.at(-1) ?? (turn.status === "failed" ? { code: turn.errorCode, message: turn.errorMessage } : undefined);
  const added = Boolean(turn.steers?.length) || segments.some((seg) => seg.steerAfter);
  // Never the caller's "in the cloud": that is also true for a managed machine, which has its own card.
  const cloudTurn = Boolean(turn.sandboxRequestId || turn.sandboxStatus || turn.setupStatus || setupView?.cloud);
  const line = (code: string | undefined, message: string | undefined, final: boolean) => {
    if (setupFailedLive) return undefined;
    const retry = final ? onRetry : undefined;
    if (isCloudProblem(code, cloudTurn)) {
      return <CloudTurnNotice turn={turn} code={code} harnessLocked={setupView?.isSideThread} message={message ?? turn.errorMessage} onRetry={retry} canContinue={final && canContinue} retrying={retrying} />;
    }
    if (isBypassPermissionError(code, message)) {
      return <BypassPermissionNotice threadId={turn.threadId} turnId={turn.id} targetId={targetId} cwd={cwd} message={message} added={added} onRetry={retry} retrying={retrying} />;
    }
    return code === "device_offline" ? <RouteErrorNotice code={code} message={message} model={turn.modelKey} onRetry={retry} retrying={retrying} /> : undefined;
  };
  const said = ({ code, message }: Pick<ErrorBlock, "code" | "message">) =>
    `${code} ${isCloudProblem(code, cloudTurn) ? cloudProblem({ code, message: message ?? turn.errorMessage, modelKey: turn.modelKey }).text : message}`;
  return {
    turn: line(last?.code, last?.message, true),
    block: (block) => {
      const at = errors.findIndex((e) => e === block);
      const notice = line(block.code, block.message, block === last);
      return notice && errors.slice(at + 1).some((e) => said(e) === said(block)) ? null : notice;
    },
  };
}
