import * as React from "react";
import { AlertCircle, ArrowRight, RotateCcw } from "lucide-react";
import { useEditTurn, type TurnRecord } from "@ton618/core";
import { Button, DotGridLoader, TextShimmer, cn, toast } from "@ton618/ui";
import { FundingSheet, type FundingNeed } from "../billing/funding-sheet";
import { machineFailureCopy, machineStageCopy } from "../machines/machine-model";
import { AppLink } from "../navigation";
import { buildMachineRetryInput, canRetryMachineFailure } from "./machine-retry";

/**
 * Quiet status line at the top of a running turn while its cloud machine wakes
 * ("Waking machine…", "Restoring checkpoint…", "Running setup…"). Cleared at "ready".
 */
export function MachineStatusLine({
  status,
}: {
  status: NonNullable<TurnRecord["machineStatus"]>;
}): React.JSX.Element {
  const failed = status.stage === "failed";
  const copy = machineStageCopy(status.stage);
  return (
    <div
      data-slot="machine-status-line"
      data-stage={status.stage}
      aria-live="polite"
      className={cn(
        "glass-rise-in flex min-h-6 items-center gap-2 text-[13px] leading-[18px]",
        failed ? "text-destructive" : "text-muted-foreground-1",
      )}
    >
      {failed ? (
        <AlertCircle className="size-3.5 shrink-0" />
      ) : (
        <DotGridLoader size={11} label={copy} className="shrink-0 text-muted-foreground-1" />
      )}
      {failed ? (
        <span className="font-medium">{copy}</span>
      ) : (
        <TextShimmer tone="secondary" className="font-medium">
          {copy}
        </TextShimmer>
      )}
      {status.message && status.message !== copy && (
        <span
          className={cn(
            "min-w-0 truncate",
            failed ? "text-destructive/85" : "text-muted-foreground-2",
          )}
          title={status.message}
        >
          {status.message}
        </span>
      )}
    </div>
  );
}

/** What the failure card needs to replay a turn whose sandbox failed ("Retry"). */
export interface MachineFailureRetry {
  threadId: string;
  turn: TurnRecord;
  /** Only the thread's latest turn can be replayed. */
  isLatestTurn: boolean;
  /** Another turn is running in the thread. */
  threadBusy: boolean;
}

/**
 * Friendly card for machine & billing failures (`out_of_credits`, `model_out_of_credits`,
 * `machine_capacity`, `machine_unavailable`, `machine_crash_loop`…) with direct funding actions
 * or a link to fix it. Sandbox failures (`machine_disconnected`, `machine_unavailable`,
 * `machine_error`, `machine_crash_loop`) of the latest turn also offer "Retry", which replays
 * the turn with its original message, attachments and settings. Returns null for other codes.
 */
export function MachineFailureNotice({
  code,
  message,
  retry,
}: {
  code?: string;
  message?: string;
  retry?: MachineFailureRetry;
}): React.JSX.Element | null {
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const editTurn = useEditTurn();
  const copy = machineFailureCopy(code);
  if (!copy) return null;

  const canRetry =
    retry !== undefined &&
    canRetryMachineFailure(code, {
      isLatestTurn: retry.isLatestTurn,
      threadBusy: retry.threadBusy,
    });
  const retrying = editTurn.isPending;
  const onRetry = () => {
    if (!retry || retrying) return;
    editTurn.mutate(
      {
        threadId: retry.threadId,
        turnId: retry.turn.id,
        input: buildMachineRetryInput(retry.turn),
      },
      { onError: (err) => toast.error(`Couldn't retry: ${err.message}`) },
    );
  };

  const isCreditsFailure =
    code === "out_of_credits" || code === "model_out_of_credits";
  const fundingNeeds: FundingNeed[] =
    code === "model_out_of_credits" ? ["llm"] : ["machine"];

  return (
    <>
      <div
        data-slot="machine-failure"
        data-code={code}
        className="mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border border-border-1 bg-destructive-soft/35 px-3.5 py-2.5 text-caption"
      >
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <div className="flex flex-col gap-0.5">
            <span className="font-medium text-destructive">{copy.title}</span>
            <span className="text-foreground/85">{copy.body}</span>
            {message && message !== copy.title && (
              <span className="text-micro text-muted-foreground-2">{message}</span>
            )}
          </div>

          {isCreditsFailure ? (
            <div className="flex flex-wrap items-center gap-2 pt-0.5">
              <Button
                type="button"
                size="xs"
                onClick={() => setFundingOpen(true)}
              >
                Add credits
              </Button>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => setFundingOpen(true)}
              >
                Choose a plan
              </Button>
              <AppLink
                to="/settings/billing"
                className="inline-flex items-center gap-1 px-1 text-micro font-medium text-muted-foreground-1 underline-offset-4 hover:text-foreground hover:underline"
              >
                <span>Open billing</span>
                <ArrowRight className="size-3" />
              </AppLink>
            </div>
          ) : canRetry ? (
            <div className="flex flex-wrap items-center gap-2 pt-0.5">
              <Button
                type="button"
                size="xs"
                data-slot="machine-failure-retry"
                disabled={retrying}
                aria-busy={retrying}
                onClick={onRetry}
              >
                {retrying ? (
                  <DotGridLoader size={10} label="Retrying" className="shrink-0" />
                ) : (
                  <RotateCcw className="size-3" />
                )}
                <span>Retry</span>
              </Button>
              <AppLink
                to={copy.link.to}
                className="inline-flex items-center gap-1 px-1 text-micro font-medium text-muted-foreground-1 underline-offset-4 hover:text-foreground hover:underline"
              >
                <span>{copy.link.label}</span>
                <ArrowRight className="size-3" />
              </AppLink>
            </div>
          ) : (
            <AppLink
              to={copy.link.to}
              className="mt-0.5 inline-flex w-fit items-center gap-1 font-medium text-foreground underline-offset-4 hover:underline"
            >
              <span>{copy.link.label}</span>
              <ArrowRight className="size-3" />
            </AppLink>
          )}
        </div>
      </div>

      {isCreditsFailure && (
        <FundingSheet
          open={fundingOpen}
          onOpenChange={setFundingOpen}
          needs={fundingNeeds}
        />
      )}
    </>
  );
}
