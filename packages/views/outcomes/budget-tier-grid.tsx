import * as React from "react";
import type { OutcomeBudgetTier } from "@ton618/core";
import {
  Button,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { formatBudgetShape, formatUsd } from "./outcome-model";

export interface BudgetTierGridProps {
  tiers: readonly OutcomeBudgetTier[];
  selected: number | "custom";
  onSelect: (next: number | "custom") => void;
  canManage: boolean;
  busy: boolean;
  customDraft: string;
  onCustomDraftChange: (value: string) => void;
  customUsd: number | null;
  customInputRef: React.RefObject<HTMLInputElement | null>;
  validAmount: boolean;
  onApprove: () => void;
}

const TIER_BASE_CLASS =
  "group h-auto w-full min-w-0 flex-col items-stretch justify-start gap-1 rounded-[6px] border-[0.5px] px-2.5 py-2 text-left font-normal whitespace-normal outline-none transition-[border-color,background-color,box-shadow] duration-fast ease-out-quint motion-reduce:transition-none active:brightness-100 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring/40";

const TIER_SELECTED_CLASS =
  "border-transparent bg-card ring-1 ring-foreground hover:bg-card";

const TIER_IDLE_CLASS =
  "border-border-2 bg-card hover:border-border-3 hover:bg-card-hover";

/**
 * Budget limit tier radiogroup for ApproveGoalCard (UI-REVIEW B):
 * - 2×2 under 720px card width (`@container/approve-card`), 4 equal columns at >= 720px.
 * - Single-line truncated descriptions with Tooltip for full text (even heights across all tiers).
 * - Selected tier uses a crisp 1px foreground ring (no grey fill or thicker border).
 */
export function BudgetTierGrid({
  tiers,
  selected,
  onSelect,
  canManage,
  busy,
  customDraft,
  onCustomDraftChange,
  customUsd,
  customInputRef,
  validAmount,
  onApprove,
}: BudgetTierGridProps): React.JSX.Element {
  return (
    <div
      role="radiogroup"
      aria-label="Budget limit"
      data-slot="budget-tier-grid"
      className="grid grid-cols-2 gap-2 @[720px]/approve-card:grid-cols-4"
    >
      {tiers.map((tier, idx) => {
        const isSelected = selected === idx;
        const tierAmount =
          tier.oneTimeUsd > 0
            ? formatUsd(tier.oneTimeUsd)
            : formatBudgetShape(0, tier.recurringUsd, tier.recurringPeriod);
        const tierButton = (
          <Button
            type="button"
            variant="ghost"
            role="radio"
            aria-checked={isSelected}
            disabled={!canManage || busy}
            data-slot="budget-tier"
            data-tier={idx + 1}
            data-selected={isSelected ? "true" : undefined}
            onClick={() => onSelect(idx)}
            className={cn(
              TIER_BASE_CLASS,
              canManage ? "cursor-pointer" : "cursor-default",
              isSelected ? TIER_SELECTED_CLASS : TIER_IDLE_CLASS,
            )}
          >
            <div className="flex w-full items-center gap-1.5">
              <span
                aria-hidden="true"
                className={cn(
                  "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[4px] border-[0.5px] text-[11px] leading-none font-medium tabular-nums transition-colors duration-fast ease-out-quint",
                  isSelected
                    ? "border-foreground bg-foreground text-background"
                    : "border-border-2 bg-secondary/80 text-muted-foreground-1",
                )}
              >
                {idx + 1}
              </span>
              <span className="truncate text-[13px] leading-5 font-semibold tracking-[-0.01em] text-foreground tabular-nums">
                {tierAmount}
              </span>
              {tier.suggested && (
                <span className="ml-auto shrink-0 text-[11px] font-medium text-muted-foreground-2">
                  Suggested
                </span>
              )}
            </div>
            <span
              data-slot="budget-tier-description"
              className="block w-full truncate pl-[24px] text-[11px] leading-4 text-muted-foreground-2"
            >
              {tier.label}
            </span>
          </Button>
        );

        return tier.label ? (
          <Tooltip key={`${idx}-${tier.oneTimeUsd}-${tier.label}`}>
            <TooltipTrigger render={tierButton} />
            <TooltipContent side="bottom" className="max-w-[260px]">
              {tier.label}
            </TooltipContent>
          </Tooltip>
        ) : (
          <React.Fragment key={`${idx}-${tier.oneTimeUsd}`}>{tierButton}</React.Fragment>
        );
      })}

      {/* Option 4: Custom */}
      <div
        role="radio"
        tabIndex={canManage ? 0 : -1}
        aria-checked={selected === "custom"}
        data-slot="budget-tier"
        data-tier="4"
        data-selected={selected === "custom" ? "true" : undefined}
        onClick={() => {
          if (!canManage || busy) return;
          onSelect("custom");
          requestAnimationFrame(() => customInputRef.current?.focus());
        }}
        onKeyDown={(e) => {
          if (!canManage || busy) return;
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onSelect("custom");
            requestAnimationFrame(() => customInputRef.current?.focus());
          }
        }}
        className={cn(
          "flex min-w-0 flex-col gap-1 rounded-[6px] border-[0.5px] px-2.5 py-2 text-left outline-none transition-[border-color,background-color,box-shadow] duration-fast ease-out-quint motion-reduce:transition-none focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring/40",
          canManage ? "cursor-pointer" : "cursor-default",
          selected === "custom" ? TIER_SELECTED_CLASS : TIER_IDLE_CLASS,
        )}
      >
        <div className="flex w-full items-center gap-1.5">
          <span
            aria-hidden="true"
            className={cn(
              "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[4px] border-[0.5px] text-[11px] leading-none font-medium tabular-nums transition-colors duration-fast ease-out-quint",
              selected === "custom"
                ? "border-foreground bg-foreground text-background"
                : "border-border-2 bg-secondary/80 text-muted-foreground-1",
            )}
          >
            4
          </span>
          <span className="truncate text-[13px] leading-5 font-medium text-foreground">Custom</span>
        </div>
        <div className="pl-[24px]">
          {selected === "custom" && canManage ? (
            <label className="flex items-baseline gap-0.5 text-[12px] leading-4 text-foreground tabular-nums">
              <span className="text-muted-foreground-2">$</span>
              <input
                ref={customInputRef}
                data-slot="custom-budget-input"
                aria-label="Custom budget limit in USD"
                inputMode="decimal"
                placeholder="0"
                value={customDraft}
                onClick={(e) => e.stopPropagation()}
                onChange={(e) => onCustomDraftChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && validAmount) {
                    e.preventDefault();
                    onApprove();
                  }
                  if (e.key === "Escape") {
                    e.currentTarget.blur();
                  }
                }}
                className="w-full min-w-0 border-0 bg-transparent p-0 text-[12px] leading-4 font-medium text-foreground tabular-nums outline-none placeholder:text-muted-foreground-3"
              />
            </label>
          ) : (
            <span
              data-slot="budget-tier-description"
              className="block truncate text-[11px] leading-4 text-muted-foreground-2 tabular-nums"
            >
              {customUsd != null ? formatUsd(customUsd) : "Set your own"}
            </span>
          )}
        </div>
      </div>
    </div>
  );
}
