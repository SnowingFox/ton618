import * as React from "react";
import type { TurnRecord } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";
import { FundingSheet } from "../billing/funding-sheet";
import { openModelPicker } from "../model-picker/model-picker";
import { useOptionalNavigation } from "../navigation";
import { cloudProblem, isCloudProblem, type CloudFix } from "./cloud-problem";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";
import type { TurnSegment } from "./transcript-segments";

/** Turns whose fix was opened. Their next step is Retry, also after a trip to another page. */
const opened = new Set<string>();

/** The line in place of a turn's error blocks and its Retry row, when Cloud is what stopped it. */
export function cloudTurnNotice({ turn, setupView, setupFailedLive, segments, onRetry, retrying }: {
  turn: TurnRecord;
  setupView?: Pick<SetupEnvironmentView, "isSideThread" | "cloud"> | null;
  /** The turn is still live, and its setup line says what failed. */
  setupFailedLive: boolean;
  segments: readonly Pick<TurnSegment, "errorBlocks">[];
  onRetry?: () => void;
  retrying: boolean;
}): React.JSX.Element | undefined {
  const last = segments.flatMap((seg) => seg.errorBlocks).at(-1);
  const code = last?.code ?? (turn.status === "failed" ? turn.errorCode : undefined);
  // Never the caller's "in the cloud": that is also true for a managed machine, which has its own card.
  const cloudTurn = Boolean(turn.sandboxRequestId || turn.sandboxStatus || turn.setupStatus || setupView?.cloud);
  if (setupFailedLive || !isCloudProblem(code, cloudTurn)) return undefined;
  return <CloudTurnNotice turn={turn} code={code} harnessLocked={setupView?.isSideThread} message={last?.message ?? turn.errorMessage} onRetry={onRetry} retrying={retrying} />;
}

/** The one line of a turn that Cloud stopped or never started. It carries the turn's Retry. */
function CloudTurnNotice({ turn, code, message, harnessLocked, onRetry, retrying }: {
  turn: Pick<TurnRecord, "id" | "modelKey" | "sandboxRequestId" | "sandboxStatus">;
  code: string;
  message?: string;
  /** A side thread runs with its parent's harness. */
  harnessLocked?: boolean;
  /** Only when the turn can be sent again. */
  onRetry?: () => void;
  retrying: boolean;
}): React.JSX.Element {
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
      action={<FixAction turnId={turn.id} fix={harnessLocked && problem.fix === "switch_harness" ? "retry" : problem.fix} onRetry={onRetry} retrying={retrying} />}
    >
      {problem.text}
    </Notice>
  );
}

const LINKS: Partial<Record<CloudFix, { label: string; href: string }>> = {
  add_key: { label: "Add an API key", href: "/settings/models" },
  show_sandboxes: { label: "Show sandboxes", href: "/devices/cloud" },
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
