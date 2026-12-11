import * as React from "react";
import { AlertCircle, ArrowRight } from "lucide-react";
import type { TurnRecord } from "@ton618/core";
import { Button, DotGridLoader, TextShimmer, cn } from "@ton618/ui";
import { FundingSheet, type FundingNeed } from "../billing/funding-sheet";
import { machineFailureCopy, machineStageCopy } from "../machines/machine-model";
import { AppLink } from "../navigation";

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
