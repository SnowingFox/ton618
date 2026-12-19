import * as React from "react";
import { Minimize2 } from "lucide-react";
import {
  useThreadContext,
  type ContextCategory,
  type ThreadContextUsage,
} from "@ton618/core";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Sheet,
  SheetContent,
  SheetTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  ModelName,
} from "@ton618/ui";
import { formatTokens } from "../common/format";
import { useIsMobile } from "./use-is-mobile";

export interface ContextUsageButtonProps {
  threadId?: string | null;
  onCompact?: () => void;
  className?: string;
}

/**
 * Restrained monochrome + muted warm/earthy swatch palette (no blue/indigo/cyan).
 * Each color works in both light and dark mode.
 */
const CATEGORY_COLORS: Record<string, string> = {
  messages: "bg-foreground/80",
  system_prompt: "bg-[#8a7968] [.dark_&]:bg-[#a89684]",
  system_tools: "bg-[#b06850] [.dark_&]:bg-[#ca826a]",
  mcp_tools: "bg-[#b0894a] [.dark_&]:bg-[#c9a366]",
  mcp_instructions: "bg-[#96834c] [.dark_&]:bg-[#b5a168]",
  memory_files: "bg-[#6b7f66] [.dark_&]:bg-[#89a083]",
  skills: "bg-[#94686e] [.dark_&]:bg-[#b5868d]",
  subagents: "bg-[#6c6864] [.dark_&]:bg-[#97928d]",
  summary: "bg-[#9c7a56] [.dark_&]:bg-[#b89672]",
};

const FALLBACK_WARM_PALETTE: readonly string[] = [
  "bg-foreground/75",
  "bg-[#8a7968] [.dark_&]:bg-[#a89684]",
  "bg-[#b06850] [.dark_&]:bg-[#ca826a]",
  "bg-[#b0894a] [.dark_&]:bg-[#c9a366]",
  "bg-[#6b7f66] [.dark_&]:bg-[#89a083]",
  "bg-[#94686e] [.dark_&]:bg-[#b5868d]",
  "bg-[#6c6864] [.dark_&]:bg-[#97928d]",
  "bg-[#9c7a56] [.dark_&]:bg-[#b89672]",
];

export function getCategorySwatchClass(category: ContextCategory, index: number): string {
  if (category.kind === "free") {
    return "border border-border-3 bg-transparent";
  }
  if (category.kind === "buffer") {
    return "bg-muted-foreground-3/50";
  }
  if (category.kind === "deferred") {
    return "bg-muted-foreground-3/35";
  }
  return (
    CATEGORY_COLORS[category.id] ??
    FALLBACK_WARM_PALETTE[index % FALLBACK_WARM_PALETTE.length] ??
    "bg-foreground/70"
  );
}

/** Compact uppercase token count for tooltips & headers ("60.9K", "1M", "512"). */
export function formatCompactTokenCount(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return "0";
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000;
    const rounded = Number(m.toFixed(1));
    return Number.isInteger(rounded) ? `${rounded}M` : `${rounded}M`;
  }
  if (tokens >= 1_000) {
    const k = tokens / 1_000;
    const rounded = k >= 100 ? Math.round(k) : Number(k.toFixed(1));
    return `${rounded}K`;
  }
  return String(Math.round(tokens));
}

export function formatContextPercent(percent: number, usedTokens: number): string {
  const clamped = Math.max(0, Math.min(100, percent));
  if (usedTokens > 0 && clamped < 1) return "<1%";
  return `${Math.round(clamped)}%`;
}

export function partitionContextCategories(categories: readonly ContextCategory[]): {
  used: ContextCategory[];
  muted: ContextCategory[];
  buffer: ContextCategory | undefined;
} {
  const used: ContextCategory[] = [];
  const muted: ContextCategory[] = [];
  let buffer: ContextCategory | undefined;

  for (const cat of categories) {
    if (cat.kind === "used") {
      used.push(cat);
    } else {
      muted.push(cat);
      if (cat.kind === "buffer" && !buffer) buffer = cat;
    }
  }
  return { used, muted, buffer };
}

function ContextProgressRing({
  percent,
}: {
  percent: number;
}): React.JSX.Element {
  const clamped = Math.max(0, Math.min(100, percent));
  const r = 5.6;
  const circumference = 2 * Math.PI * r;
  // Keep a small visible arc whenever >0% so the ring reads as active.
  const visualPct = clamped > 0 ? Math.max(3, clamped) : 0;
  const dashOffset = circumference * (1 - visualPct / 100);
  const strokeClass =
    clamped >= 95
      ? "stroke-destructive/85"
      : clamped > 80
        ? "stroke-orange-600 [.dark_&]:stroke-orange-400"
        : "stroke-foreground/75";

  return (
    <svg
      width={14}
      height={14}
      viewBox="0 0 16 16"
      aria-hidden="true"
      className="shrink-0"
    >
      <circle
        cx={8}
        cy={8}
        r={r}
        fill="none"
        strokeWidth={1.8}
        className="stroke-border-2"
      />
      <circle
        cx={8}
        cy={8}
        r={r}
        fill="none"
        strokeWidth={1.8}
        strokeLinecap="round"
        strokeDasharray={circumference}
        strokeDashoffset={dashOffset}
        transform="rotate(-90 8 8)"
        className={cn(
          "transition-[stroke-dashoffset,stroke] duration-300 ease-out motion-reduce:transition-none",
          strokeClass,
        )}
      />
    </svg>
  );
}

function ContextUsageBody({
  usage,
  onCompact,
  onClose,
}: {
  usage: ThreadContextUsage;
  onCompact?: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const [hoveredId, setHoveredId] = React.useState<string | null>(null);

  const clampedPercent = Math.max(0, Math.min(100, usage.percent));
  const pctLabel = formatContextPercent(clampedPercent, usage.usedTokens);
  const usedLabel = formatCompactTokenCount(usage.usedTokens);
  const maxLabel = formatCompactTokenCount(usage.maxTokens);
  const isWarning = clampedPercent > 80;
  const isEstimate = usage.source === "estimate";

  const { used, muted, buffer } = React.useMemo(
    () => partitionContextCategories(usage.categories ?? []),
    [usage.categories],
  );

  const visibleSegments = React.useMemo(
    () => used.filter((c) => c.tokens > 0),
    [used],
  );

  const bufferPct =
    buffer && buffer.tokens > 0 && usage.maxTokens > 0
      ? Math.min(35, (buffer.tokens / usage.maxTokens) * 100)
      : 0;

  return (
    <div data-slot="context-usage-panel" className="flex flex-col">
      {/* Header */}
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-label font-medium text-foreground">Context Usage</span>
        <span
          className={cn(
            "text-caption font-medium tabular-nums",
            isWarning ? "text-orange-700 [.dark_&]:text-orange-400" : "text-foreground",
          )}
        >
          {pctLabel} Full
        </span>
      </div>
      <div className="mt-0.5 flex items-center justify-between gap-2 text-micro text-muted-foreground-2 tabular-nums">
        <span>
          {isEstimate ? "~" : ""}
          {usedLabel} / {maxLabel} tokens
        </span>
        {usage.model && <ModelName name={usage.model} size={11} />}
      </div>

      {/* Segmented progress bar */}
      <div
        data-slot="context-usage-bar"
        className="relative mt-2.5 flex h-2 w-full items-stretch overflow-hidden rounded-full bg-secondary"
        onMouseLeave={() => setHoveredId(null)}
      >
        <div className="flex h-full min-w-0 flex-1 items-stretch gap-px">
          {visibleSegments.map((cat, idx) => {
            const pct =
              usage.maxTokens > 0
                ? Math.min(100, (cat.tokens / usage.maxTokens) * 100)
                : 0;
            const dimmed = hoveredId !== null && hoveredId !== cat.id;
            const active = hoveredId === cat.id;
            return (
              <div
                key={cat.id}
                data-slot="context-bar-segment"
                data-category-id={cat.id}
                data-active={active || undefined}
                style={{ width: `${pct}%`, minWidth: 3 }}
                onMouseEnter={() => setHoveredId(cat.id)}
                title={`${cat.label}: ${formatTokens(cat.tokens)}`}
                className={cn(
                  "h-full cursor-default first:rounded-l-full last:rounded-r-full transition-opacity duration-150",
                  getCategorySwatchClass(cat, idx),
                  dimmed && "opacity-30",
                )}
              />
            );
          })}
        </div>
        {buffer && bufferPct > 0 && (
          <div
            data-slot="context-bar-buffer"
            data-category-id={buffer.id}
            style={{ width: `${bufferPct}%` }}
            onMouseEnter={() => setHoveredId(buffer.id)}
            title={`${buffer.label}: ${formatTokens(buffer.tokens)}`}
            className={cn(
              "h-full shrink-0 border-l border-card/70 bg-muted-foreground-3/30 transition-opacity duration-150",
              hoveredId !== null && hoveredId !== buffer.id && "opacity-35",
            )}
          />
        )}
      </div>

      {/* Used category list */}
      {used.length > 0 && (
        <div
          className="mt-2.5 flex flex-col gap-0.5"
          onMouseLeave={() => setHoveredId(null)}
        >
          {used.map((cat, idx) => {
            const active = hoveredId === cat.id;
            return (
              <div
                key={cat.id}
                data-slot="context-category-row"
                data-category-id={cat.id}
                data-highlighted={active ? "" : undefined}
                onMouseEnter={() => setHoveredId(cat.id)}
                className={cn(
                  "flex h-6 items-center gap-2 rounded px-1.5 text-caption transition-colors",
                  active && "bg-popover-hover",
                )}
              >
                <span
                  aria-hidden="true"
                  className={cn(
                    "size-2 shrink-0 rounded-[2px]",
                    getCategorySwatchClass(cat, idx),
                  )}
                />
                <span className="min-w-0 flex-1 truncate text-foreground">
                  {cat.label}
                </span>
                <span className="shrink-0 font-mono text-micro tabular-nums text-muted-foreground-1">
                  {formatTokens(cat.tokens)}
                </span>
              </div>
            );
          })}
        </div>
      )}

      {/* Muted bottom rows (deferred / buffer / free) */}
      {muted.length > 0 && (
        <div
          className="mt-1.5 flex flex-col gap-0.5 border-t border-border-1 pt-1.5"
          onMouseLeave={() => setHoveredId(null)}
        >
          {muted.map((cat, idx) => {
            const active = hoveredId === cat.id;
            return (
              <div
                key={cat.id}
                data-slot="context-category-row"
                data-category-id={cat.id}
                data-highlighted={active ? "" : undefined}
                onMouseEnter={() => setHoveredId(cat.id)}
                className={cn(
                  "flex h-6 items-center gap-2 rounded px-1.5 text-caption transition-colors",
                  active && "bg-popover-hover",
                )}
              >
                <span
                  aria-hidden="true"
                  className={cn(
                    "size-2 shrink-0 rounded-[2px]",
                    getCategorySwatchClass(cat, idx),
                  )}
                />
                <span className="min-w-0 flex-1 truncate text-muted-foreground-2">
                  {cat.label}
                </span>
                <span className="shrink-0 font-mono text-micro tabular-nums text-muted-foreground-2">
                  {formatTokens(cat.tokens)}
                </span>
              </div>
            );
          })}
        </div>
      )}

      {/* Footer: Compact conversation + estimated note */}
      {(onCompact || isEstimate) && (
        <div className="mt-2 flex items-center justify-between gap-2 border-t border-border-1 pt-2">
          {isEstimate ? (
            <span
              data-slot="context-estimate-note"
              className="text-micro text-muted-foreground-3"
            >
              Estimated
            </span>
          ) : (
            <span />
          )}
          {onCompact && (
            <Button variant="ghost"
              type="button"
              data-slot="context-compact-button"
              onClick={() => {
                onClose();
                onCompact();
              }}
              className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md bg-secondary px-2.5 text-caption font-medium text-foreground transition-colors outline-none hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <Minimize2 className="size-3 shrink-0 text-muted-foreground-1" />
              <span>Compact conversation</span>
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * Circular context-window indicator in the composer toolbar with a compact
 * "Context Usage" breakdown popover (desktop) / bottom sheet (mobile).
 * Automatically hides when the thread has no context data or the endpoint 404s.
 */
export function ContextUsageButton({
  threadId,
  onCompact,
  className,
}: ContextUsageButtonProps): React.JSX.Element | null {
  const isMobile = useIsMobile();
  const [open, setOpen] = React.useState(false);
  const query = useThreadContext(threadId);

  if (!threadId || query.isError || !query.data || query.data.maxTokens <= 0) {
    return null;
  }

  const usage = query.data;
  const pctLabel = formatContextPercent(usage.percent, usage.usedTokens);
  const tooltipText = `Context: ${pctLabel} (${formatCompactTokenCount(usage.usedTokens)} / ${formatCompactTokenCount(usage.maxTokens)})`;

  const triggerClass = cn(
    "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-full transition-colors outline-none hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40 data-[popup-open]:bg-secondary",
    open && "bg-secondary",
    className,
  );

  if (isMobile) {
    return (
      <>
        <Button variant="ghost"
          type="button"
          data-slot="context-usage-trigger"
          aria-label={tooltipText}
          onClick={() => setOpen(true)}
          className={triggerClass}
        >
          <ContextProgressRing percent={usage.percent} />
        </Button>

        <Sheet open={open} onOpenChange={setOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            className="max-h-[82dvh] gap-0 overflow-y-auto rounded-t-2xl px-4 pt-2.5 pb-[calc(1rem+var(--safe-bottom))]"
          >
            <div className="mx-auto mb-3 h-1 w-9 rounded-full bg-border-3" aria-hidden="true" />
            <SheetTitle className="sr-only">Context Usage</SheetTitle>
            <ContextUsageBody
              usage={usage}
              onCompact={onCompact}
              onClose={() => setOpen(false)}
            />
          </SheetContent>
        </Sheet>
      </>
    );
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <Tooltip>
        <TooltipTrigger
          render={
            <PopoverTrigger
              render={
                <Button variant="ghost"
                  type="button"
                  data-slot="context-usage-trigger"
                  aria-label={tooltipText}
                  className={triggerClass}
                />
              }
            />
          }
        >
          <ContextProgressRing percent={usage.percent} />
        </TooltipTrigger>
        <TooltipContent side="top">{tooltipText}</TooltipContent>
      </Tooltip>

      <PopoverContent
        side="top"
        align="end"
        sideOffset={8}
        data-slot="context-usage-popover"
        className="w-72 gap-0 rounded-(--radius-overlay) p-3 shadow-[var(--sh-overlay)]"
      >
        <ContextUsageBody
          usage={usage}
          onCompact={onCompact}
          onClose={() => setOpen(false)}
        />
      </PopoverContent>
    </Popover>
  );
}
