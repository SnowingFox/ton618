import * as React from "react";
import { ArrowLeft, ArrowRight } from "lucide-react";
import { Button, DotGridLoader, Pressable, Skeleton, cn } from "@ton618/ui";
import { ONBOARDING_STEPS } from "./onboarding-model";

const S = ONBOARDING_STEPS;

export interface OnboardingStepProgressProps {
  step: number;
  /** The steps that this person has. */
  steps: readonly number[];
  /** Whether `steps` is final. */
  known: boolean;
  stepName: string;
  canAdvance: boolean;
  onSelectStep: (step: number) => void;
}

export function OnboardingStepProgress({
  step,
  steps,
  known,
  stepName,
  canAdvance,
  onSelectStep,
}: OnboardingStepProgressProps): React.JSX.Element {
  const at = steps.indexOf(step) + 1;
  return (
    <div className="flex items-center justify-between gap-4 px-5 pt-5 sm:px-7 sm:pt-6">
      <span className="min-w-0 truncate text-micro font-medium text-muted-foreground-2 tabular-nums">
        {known ? <>Step {at} of {steps.length}</> : <Skeleton className="inline-block h-3 w-14 align-middle" />}
        <span className="px-1.5 text-muted-foreground-3">·</span>
        <span className="text-muted-foreground-1">{stepName}</span>
      </span>
      <div
        role="group"
        aria-label={known ? `Step ${at} of ${steps.length}` : undefined}
        className="flex h-4 shrink-0 items-center gap-1"
      >
        {known && steps.map((s, idx) => {
          const isCurrent = s === step;
          const isDone = s < step;
          return (
            <Pressable
              key={s}
              type="button"
              aria-label={`Go to step ${idx + 1}`}
              aria-current={isCurrent ? "step" : undefined}
              disabled={s > step && !canAdvance}
              onClick={() => {
                if (s <= step || canAdvance) onSelectStep(s);
              }}
              className="group/seg flex h-4 cursor-pointer items-center outline-none focus-visible:ring-0 disabled:cursor-default disabled:opacity-100"
            >
              <span
                className={cn(
                  "h-1 rounded-full transition-[width,background-color] duration-200",
                  isCurrent
                    ? "w-6 bg-foreground"
                    : isDone
                      ? "w-3.5 bg-foreground/40 group-hover/seg:bg-foreground/70"
                      : "w-3.5 bg-border-2",
                  "group-focus-visible/seg:ring-2 group-focus-visible/seg:ring-ring/30",
                )}
              />
            </Pressable>
          );
        })}
      </div>
    </div>
  );
}

export interface OnboardingFooterProps {
  step: number;
  /** The setup ends with this step. */
  last: boolean;
  canAdvance: boolean;
  deviceAdded: boolean;
  official: boolean;
  billingLoading: boolean;
  submittingPlan: string | null;
  totalSelectedImport: number;
  importing: boolean;
  onBack: () => void;
  onNext: () => void;
  onImportSelected: () => void;
  onFinishFree: () => void;
}

export function OnboardingFooter({
  step,
  last,
  canAdvance,
  deviceAdded,
  official,
  billingLoading,
  submittingPlan,
  totalSelectedImport,
  importing,
  onBack,
  onNext,
  onImportSelected,
  onFinishFree,
}: OnboardingFooterProps): React.JSX.Element {
  return (
    <div className="flex items-center justify-between gap-2 border-t-[0.5px] border-border-1 px-5 py-3.5 sm:px-7">
      <div>
        {step > 1 && (
          <Button
            type="button"
            variant="ghost"
            disabled={Boolean(submittingPlan)}
            onClick={onBack}
            className="-ml-2.5 text-muted-foreground-1 hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" />
            <span className="max-sm:sr-only">Back</span>
          </Button>
        )}
      </div>

      <div className="ml-auto flex min-w-0 items-center justify-end gap-1.5">
        {step === S.device && !deviceAdded && (
          <Button
            type="button"
            variant="ghost"
            onClick={onNext}
            className="text-muted-foreground-1 hover:text-foreground"
          >
            Skip for now
          </Button>
        )}
        {step === S.device && deviceAdded && (
          <Button type="button" variant="outline" onClick={onNext}>
            <span>Continue</span>
            <ArrowRight className="size-3.5" />
          </Button>
        )}

        {step === S.models && (
          <Button
            type="button"
            variant="ghost"
            onClick={onNext}
            className="text-muted-foreground-1 hover:text-foreground"
          >
            <span>
              Skip{official && <span className="max-sm:hidden">, use TON 618 credits</span>}
            </span>
          </Button>
        )}

        {step === S.skills && (
          <>
            <Button
              type="button"
              variant="ghost"
              onClick={onNext}
              className="text-muted-foreground-1 hover:text-foreground"
            >
              Skip for now
            </Button>
            {totalSelectedImport > 0 ? (
              <Button
                type="button"
                variant="plate"
                disabled={importing}
                onClick={onImportSelected}
              >
                {importing ? (
                  <>
                    <DotGridLoader size={12} label="Importing" />
                    <span>Importing…</span>
                  </>
                ) : (
                  <>
                    <span>Import selected ({totalSelectedImport})</span>
                    <ArrowRight className="size-3.5" />
                  </>
                )}
              </Button>
            ) : (
              <Button type="button" variant="outline" onClick={onNext}>
                <span>Continue</span>
                <ArrowRight className="size-3.5" />
              </Button>
            )}
          </>
        )}

        {step === S.plan && (
          <Button
            type="button"
            variant="ghost"
            disabled={Boolean(submittingPlan) || billingLoading}
            onClick={onFinishFree}
            className="-mr-2.5 text-muted-foreground-1 hover:text-foreground"
          >
            {submittingPlan === "free" ? (
              <>
                <DotGridLoader size={12} label="Finishing" />
                <span>Finishing…</span>
              </>
            ) : (
              <span>
                Skip for now<span className="max-sm:hidden">, stay on Free</span>
              </span>
            )}
          </Button>
        )}

        {last && step !== S.plan && (
          <Button type="button" variant="outline" disabled={!canAdvance || Boolean(submittingPlan)} onClick={onFinishFree}>
            {submittingPlan && <DotGridLoader size={12} label="Finishing" />}
            <span>Finish setup</span>
          </Button>
        )}

        {!last && step !== S.skills && step !== S.plan && step !== S.device && (
          <Button type="button" variant="outline" disabled={!canAdvance} onClick={onNext}>
            <span>Continue</span>
            <ArrowRight className="size-3.5" />
          </Button>
        )}
      </div>
    </div>
  );
}
