import * as React from "react";
import { AlertCircle, ArrowRight, Info } from "lucide-react";
import type { TurnRecord } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  TextShimmer,
  cn,
  durationSlotWidthCh,
  formatDuration,
} from "@ton618/ui";
import { FundingSheet, type FundingNeed } from "../billing/funding-sheet";
import { machineFailureCopy, machineStageCopy } from "../machines/machine-model";
import { AppLink } from "../navigation";
import { LONG_WAIT_MS, ModelWaitLine } from "./model-wait-line";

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
      {status.message && (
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

/**
 * Quiet status line while the harness backs off after a retryable model error (429, 5xx,
 * overloaded): "Retrying · Rate limited (429) · attempt 2/10 · next in 37s". Replaces the
 * silent "Working" so a turn stuck on an exhausted gateway reads as stuck, not busy. A long wait
 * is told as a time, with Stop.
 */
export function TurnRetryLine({
  threadId,
  retrying,
}: {
  threadId: string;
  retrying: NonNullable<TurnRecord["retrying"]>;
}): React.JSX.Element {
  const retryAtMs = retrying.retryAt ? Date.parse(retrying.retryAt) : NaN;
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!Number.isFinite(retryAtMs)) return;
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [retryAtMs]);
  const remainingMs = Number.isFinite(retryAtMs) ? retryAtMs - now : NaN;
  if (retrying.retryAt && remainingMs > 0 && (retrying.retryAfterMs ?? 0) >= LONG_WAIT_MS) {
    return <ModelWaitLine threadId={threadId} until={retrying.retryAt} />;
  }
  const reason = retrying.message || "Model request failed";
  const status = retrying.errorStatus ? ` (${retrying.errorStatus})` : "";
  const attempt =
    retrying.attempt !== undefined
      ? retrying.maxRetries
        ? `attempt ${retrying.attempt}/${retrying.maxRetries}`
        : `attempt ${retrying.attempt}`
      : null;
  return (
    <div
      data-slot="turn-retry-line"
      aria-live="polite"
      className="glass-rise-in flex min-h-6 min-w-0 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-1"
      title={`${reason}${status}`}
    >
      <DotGridLoader size={11} label="Retrying" className="shrink-0 text-muted-foreground-1" />
      <TextShimmer tone="secondary" className="shrink-0 font-medium">
        Retrying
      </TextShimmer>
      <span className="min-w-0 truncate text-muted-foreground-2">
        {reason}
        {status}
      </span>
      {attempt && (
        <span className="shrink-0 text-muted-foreground-3 tabular-nums">· {attempt}</span>
      )}
      {Number.isFinite(remainingMs) && (
        <span className="shrink-0 text-muted-foreground-3 tabular-nums">
          ·{" "}
          {remainingMs > 1000 ? (
            <>
              next in{" "}
              <span
                className="inline-block text-left"
                style={{ minWidth: `${durationSlotWidthCh(remainingMs)}ch` }}
              >
                {formatDuration(remainingMs)}
              </span>
            </>
          ) : (
            "retrying now"
          )}
        </span>
      )}
    </div>
  );
}

/**
 * Friendly card for machine & billing failures (`out_of_credits`, `model_out_of_credits`,
 * `machine_capacity`, `machine_unavailable`) with direct funding actions or a link to fix it.
 * Returns null for other codes.
 */
export function MachineFailureNotice({
  code,
  message,
}: {
  code?: string;
  message?: string;
}): React.JSX.Element | null {
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const copy = machineFailureCopy(code);
  if (!copy) return null;

  const isCreditsFailure =
    code === "out_of_credits" || code === "model_out_of_credits";
  const fundingNeeds: FundingNeed[] =
    code === "model_out_of_credits" ? ["llm"] : ["machine"];

  return (
    <>
      <div
        data-slot="machine-failure"
        data-code={code}
        className={cn(
          "mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-caption",
          // Credits are a calm, fixable state, not an error (TON-92).
          isCreditsFailure
            ? "border-[0.5px] border-border-2 bg-secondary/60"
            : "border-border-1 bg-destructive-soft/35",
        )}
      >
        {isCreditsFailure ? (
          <Info className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
        ) : (
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <div className="flex flex-col gap-0.5">
            <span className={cn("font-medium", isCreditsFailure ? "text-foreground" : "text-destructive")}>
              {copy.title}
            </span>
            <span className="text-foreground/85">{copy.body}</span>
            {message && message !== copy.title && (
              <span className="text-micro text-muted-foreground-2">{message}</span>
            )}
          </div>

          {isCreditsFailure ? (
            <div className="flex flex-wrap items-center gap-2 pt-0.5">
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => setFundingOpen(true)}
              >
                Add credits
              </Button>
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
