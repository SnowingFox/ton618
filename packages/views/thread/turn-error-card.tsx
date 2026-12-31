import * as React from "react";
import { useAuthMe, useCompactThread, type ErrorBlock, type Thread, type TurnRecord } from "@ton618/core";
import { ErrorCard, ErrorCardAction, cn, toast } from "@ton618/ui";
import { canManageBilling } from "../billing/billing-plans-model";
import { FundingSheet } from "../billing/funding-sheet";
import { openModelPicker } from "../model-picker/model-picker";
import { useOptionalNavigation } from "../navigation";
import { ButtonSendContext } from "./button-send";
import { CONTINUE_MESSAGE } from "./cloud-turn-notice";
import { SetupEnvironmentLine, SetupErrorLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { formatModelDisplayName } from "./thread-metrics";
import { useThreadReadOnly } from "./thread-read-only";
import { useThreadModel } from "./thread-run-settings";
import { turnErrorCopy, type TurnErrorCopy, type TurnErrorFix } from "./turn-error-model";

export type TurnErrorFactsOfBlock = Pick<ErrorBlock, "code" | "message" | "errorKind" | "resetsAt" | "raisedBy">;

export interface TurnErrorCardProps {
  turn: TurnRecord;
  error: Partial<TurnErrorFactsOfBlock>;
  /** This is what the thread stands at, so the person can go on from here. Older cards only tell. */
  current: boolean;
  /** Sends the turn again. Missing when it can't be, as for a message of another thread. */
  onRetry?: () => void;
  retrying?: boolean;
}

/** What stopped a turn, and how to go on: one card with a title and actions per kind of failure (TON-618). */
export function TurnErrorCard(props: TurnErrorCardProps): React.JSX.Element {
  const readOnly = useThreadReadOnly();
  return props.current && !readOnly ? <CurrentErrorCard {...props} /> : <Card {...props} copy={copyOf(props)} />;
}

function copyOf({ turn, error }: TurnErrorCardProps, more: { canCompact?: boolean; canManage?: boolean; now?: number } = {}): TurnErrorCopy {
  return turnErrorCopy({ code: error.code, message: error.message, kind: error.errorKind, resetsAt: error.resetsAt, raisedBy: error.raisedBy, requestId: turn.sandboxRequestId ?? turn.sandboxStatus?.requestId, modelKey: turn.modelKey, ...more });
}

function Card({ turn, error, current, copy, actions }: TurnErrorCardProps & { copy: TurnErrorCopy; actions?: React.ReactNode }): React.JSX.Element {
  return (
    <ErrorCard
      data-slot="turn-error-card"
      data-code={error.code}
      data-kind={error.errorKind}
      data-turn={turn.id}
      tone={copy.tone}
      title={copy.title}
      actions={actions}
      details={copy.details}
      live={current}
      className="mx-[var(--ui-tool-call-card-outdent)]"
    >
      {copy.text && <p className={cn("break-words", copy.clamp && "line-clamp-2")}>{copy.text}</p>}
    </ErrorCard>
  );
}

/** Only the last card listens to the composer's model: picking one offers to send the message again with it. */
function CurrentErrorCard(props: TurnErrorCardProps): React.JSX.Element {
  const { turn, error, onRetry, retrying = false } = props;
  const nav = useOptionalNavigation();
  const model = useThreadModel();
  const compact = useCompactThread();
  const [funding, setFunding] = React.useState(false);
  const send = React.useContext(ButtonSendContext);
  const me = useAuthMe().data;
  const now = useNowAfter(error.resetsAt);
  // `/compact` is a command of Claude Code. Another agent would read it as a message.
  const canCompact = model.harness === "claude-code" && turn.harness === "claude-code" && !model.sideThread;
  const copy = copyOf(props, { canCompact, canManage: Boolean(me) && canManageBilling(me), now });
  const other = Boolean(model.modelKey) && (model.modelKey !== turn.modelKey || (Boolean(turn.routeId) && model.routeId !== turn.routeId) || model.harness !== turn.harness);

  const run = (fix: TurnErrorFix): (() => void) | undefined => {
    if (fix.pickModel) return () => openModelPicker(turn.threadId);
    if (fix.compact) return () => compact.mutate(turn.threadId, { onError: (err) => toast.error(err.message) });
    if (fix.addCredits) return () => setFunding(true);
    return nav && fix.href ? () => nav.push(fix.href!) : undefined;
  };
  const fixes = copy.fixes.flatMap((fix) => {
    const onClick = run(fix);
    return onClick ? [{ label: fix.label, onClick, disabled: Boolean(fix.compact) && compact.isPending }] : [];
  });
  const goOn = copy.retry === "continue";
  const again = goOn
    ? send ? [{ label: "Continue", onClick: () => send(CONTINUE_MESSAGE, { planMode: turn.planMode }) }] : []
    : onRetry && (other || copy.retry !== "otherModel")
    ? [{ label: retrying ? "Retrying" : other && model.modelKey !== turn.modelKey ? `Retry with ${formatModelDisplayName(model.modelKey)}` : "Retry", onClick: onRetry, disabled: retrying, title: "Send this message again" }]
    : [];
  const actions = ((other && !goOn) || copy.retry === "main" ? [...again, ...fixes] : [...fixes, ...again]).slice(0, 3);
  const credits = copy.fixes.find((fix) => fix.addCredits)?.addCredits;
  return (
    <>
      <Card
        {...props}
        copy={copy}
        actions={actions.length > 0 && actions.map(({ label, ...action }, i) => <ErrorCardAction key={label} quiet={i > 0} {...action}>{label}</ErrorCardAction>)}
      />
      {credits && <FundingSheet open={funding} onOpenChange={setFunding} needs={[credits]} />}
    </>
  );
}

/** Now, and once more when `at` has passed, so a limit that resets while the card is on the page says so. */
function useNowAfter(at?: string): number {
  const [now, setNow] = React.useState(Date.now);
  React.useEffect(() => {
    const wait = Date.parse(at ?? "") - Date.now();
    // A timer of more than 24.8 days fires at once.
    if (!(wait > 0) || wait > 2 ** 31 - 2000) return;
    const timer = window.setTimeout(() => setNow(Date.now()), wait + 1000);
    return () => window.clearTimeout(timer);
  }, [at]);
  return now;
}

/** A turn that never started because its repository couldn't be checked out: one line in the
 * error tone; the current one carries the fix (TON-88). */
export function CheckoutFailedLine({
  message,
  setupView,
  setupThread,
}: {
  message?: string;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
}): React.JSX.Element {
  if (setupView?.phase === "error") {
    return <SetupEnvironmentLine view={setupView} thread={setupThread} />;
  }
  return (
    <div data-slot="checkout-failed">
      <SetupErrorLine message={message || "Couldn't check out the repository"} />
    </div>
  );
}
