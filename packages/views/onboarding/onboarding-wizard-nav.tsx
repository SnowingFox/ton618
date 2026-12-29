import * as React from "react";
import { ArrowLeft, ArrowRight } from "lucide-react";
import { Button, DotGridLoader, Pressable, cn } from "@ton618/ui";
import type { OnboardingStepId } from "./onboarding-model";

export interface OnboardingStepProgressProps {
  step: number;
  /** How many steps this person has. */
  total: number;
  stepName: string;
  canAdvance: boolean;
  onSelectStep: (step: number) => void;
}

export function OnboardingStepProgress({
  step,
  total,
  stepName,
  canAdvance,
  onSelectStep,
}: OnboardingStepProgressProps): React.JSX.Element {
  return (
    <div className="flex items-center justify-between gap-4 px-5 pt-5 sm:px-7 sm:pt-6">
      <span className="min-w-0 truncate text-micro font-medium text-muted-foreground-2 tabular-nums">
        Step {step} of {total}
        <span className="px-1.5 text-muted-foreground-3">·</span>
        <span className="text-muted-foreground-1">{stepName}</span>
      </span>
      <div
        role="group"
        aria-label={`Step ${step} of ${total}`}
        className="flex shrink-0 items-center gap-1"
      >
        {Array.from({ length: total }, (_, idx) => {
          const s = idx + 1;
          const isCurrent = s === step;
          const isDone = s < step;
          return (
            <Pressable
              key={s}
              type="button"
              aria-label={`Go to step ${s}`}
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

function Finishing(): React.JSX.Element {
  return (
    <>
      <DotGridLoader size={12} label="Finishing" />
      <span>Finishing…</span>
    </>
  );
}

export interface OnboardingFooterProps {
  step: number;
  /** Which of the wizard's own steps it is; null for an added one. */
  stepId: OnboardingStepId | null;
  /** The step's `useDone`. */
  done: boolean | undefined;
  /** No step follows: its button finishes onboarding. */
  isLast: boolean;
  canAdvance: boolean;
  official: boolean;
  included: boolean;
  billingLoading: boolean;
  submittingPlan: string | null;
  onBack: () => void;
  /** To the next step; on the last one it finishes. */
  onNext: () => void;
}

export function OnboardingFooter({
  step,
  stepId,
  done,
  isLast,
  canAdvance,
  official,
  included,
  billingLoading,
  submittingPlan,
  onBack,
  onNext,
}: OnboardingFooterProps): React.JSX.Element {
  const finishing = submittingPlan === "free";
  const plan = stepId === "plan";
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
        {!plan && !finishing && !done && (
          <Button
            type="button"
            variant="ghost"
            onClick={onNext}
            className="text-muted-foreground-1 hover:text-foreground"
          >
            Skip for now
          </Button>
        )}

        {stepId === "models" && (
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

        {plan && (
          <Button
            type="button"
            variant="ghost"
            disabled={Boolean(submittingPlan) || billingLoading}
            onClick={onNext}
            className="-mr-2.5 text-muted-foreground-1 hover:text-foreground"
          >
            {finishing ? (
              <Finishing />
            ) : included ? (
              <span>{isLast ? "Finish setup" : "Continue"}</span>
            ) : (
              <span>
                Skip for now<span className="max-sm:hidden">, stay on Free</span>
              </span>
            )}
          </Button>
        )}

        {!plan && (finishing || done) && (
          <Button type="button" variant="outline" disabled={!canAdvance || Boolean(submittingPlan)} onClick={onNext}>
            {finishing ? (
              <Finishing />
            ) : isLast ? (
              <span>Finish setup</span>
            ) : (
              <>
                <span>Continue</span>
                <ArrowRight className="size-3.5" />
              </>
            )}
          </Button>
        )}
      </div>
    </div>
  );
}
