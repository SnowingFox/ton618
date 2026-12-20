import * as React from "react";
import {
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
  Layers,
} from "lucide-react";
import { safeHttpUrl, usePlatform, type PullRequestInfo, type PullRequestState } from "@ton618/core";
import { Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { formatPRLabel } from "./pr-refs";

export interface PullRequestStateMeta {
  label: string;
  iconClass: string;
  pillClass: string;
  Icon: React.ComponentType<{ className?: string }>;
}

export function prStateMeta(state: PullRequestState): PullRequestStateMeta {
  switch (state) {
    case "merged":
      return {
        label: "Merged",
        iconClass: "text-purple-600 dark:text-purple-400",
        pillClass: "bg-purple-500/12 text-purple-600 dark:text-purple-400",
        Icon: GitMerge,
      };
    case "draft":
      return {
        label: "Draft",
        iconClass: "text-muted-foreground-2",
        pillClass: "bg-secondary text-muted-foreground-1",
        Icon: GitPullRequestDraft,
      };
    case "closed":
      return {
        label: "Closed",
        iconClass: "text-destructive",
        pillClass: "bg-destructive-soft text-destructive",
        Icon: GitPullRequestClosed,
      };
    case "open":
    default:
      return {
        label: "Open",
        iconClass: "text-success",
        pillClass: "bg-success/12 text-success",
        Icon: GitPullRequest,
      };
  }
}

export interface PullRequestChecksMeta {
  state: "passing" | "failing" | "pending";
  label: string;
  shortLabel: string;
  dotClass: string;
  textClass: string;
  pillClass: string;
}

export function prChecksMeta(
  checksState: PullRequestInfo["checksState"],
): PullRequestChecksMeta | null {
  switch (checksState) {
    case "passing":
      return {
        state: "passing",
        label: "Checks passing",
        shortLabel: "Passing",
        dotClass: "bg-success",
        textClass: "text-success",
        pillClass: "bg-success/12 text-success",
      };
    case "failing":
      return {
        state: "failing",
        label: "Checks failing",
        shortLabel: "Failing",
        dotClass: "bg-destructive",
        textClass: "text-destructive",
        pillClass: "bg-destructive-soft text-destructive",
      };
    case "pending":
      return {
        state: "pending",
        label: "Checks pending",
        shortLabel: "Pending",
        dotClass: "bg-warning-fg",
        textClass: "text-warning-fg",
        pillClass: "bg-warning-subtle text-warning-fg",
      };
    case "none":
    default:
      return null;
  }
}

export function formatPRReviewDecision(
  decision: string | undefined,
): { label: string; className: string } | null {
  const normalized = decision?.trim().toUpperCase();
  if (!normalized) return null;
  switch (normalized) {
    case "APPROVED":
      return {
        label: "Approved",
        className: "bg-success/12 text-success",
      };
    case "CHANGES_REQUESTED":
      return {
        label: "Changes requested",
        className: "bg-destructive-soft text-destructive",
      };
    case "REVIEW_REQUIRED":
      return {
        label: "Review required",
        className: "bg-secondary text-muted-foreground-1",
      };
    default: {
      const readable = normalized
        .toLowerCase()
        .replace(/_/g, " ")
        .replace(/^\w/, (c) => c.toUpperCase());
      return {
        label: readable,
        className: "bg-secondary text-muted-foreground-1",
      };
    }
  }
}

export interface PullRequestBadgeProps {
  pr: PullRequestInfo;
  /** Compact mode renders `#137` without the repo prefix (e.g. sidebar branch header). */
  compact?: boolean;
  /** Pill surface for TopBar / prominent headers vs inline quiet link for cards & rows. */
  variant?: "inline" | "pill";
  className?: string;
}

/**
 * Clickable GitHub Pull Request badge (`repo#137` or `#137`) with semantic state
 * icon/color, optional stack position and CI checks indicator, and hover tooltip.
 */
export function PullRequestBadge({
  pr,
  compact = false,
  variant = "inline",
  className,
}: PullRequestBadgeProps): React.JSX.Element {
  const platform = usePlatform();
  const { label: stateLabel, iconClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const review = formatPRReviewDecision(pr.reviewDecision);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const stackLabel = hasStack ? `${pr.stackPosition}/${pr.stackSize}` : null;
  const text = formatPRLabel(pr, compact);
  const safeUrl = safeHttpUrl(pr.url);

  const handleClick = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (safeUrl) void platform.openExternal(safeUrl);
  };

  const triggerClass = cn(
    "inline-flex shrink-0 items-center gap-1 whitespace-nowrap font-mono tabular-nums outline-none transition-colors",
    safeUrl && "cursor-pointer",
    variant === "pill"
      ? "h-6 rounded-md border-[0.5px] border-border-1 bg-secondary/50 px-1.5 text-[11.5px] text-foreground/85 hover:border-border-2 hover:bg-secondary hover:text-foreground"
      : "rounded-sm px-0.5 text-[11.5px] text-muted-foreground-2 hover:text-foreground hover:underline",
    className,
  );

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          safeUrl ? (
            <a
              href={safeUrl}
              target="_blank"
              rel="noopener noreferrer"
              onClick={handleClick}
              data-slot="pr-badge"
              data-pr-state={pr.state}
              className={triggerClass}
            />
          ) : (
            <span
              data-slot="pr-badge"
              data-pr-state={pr.state}
              className={triggerClass}
            />
          )
        }
      >
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", iconClass)} />
        <span>{text}</span>
        {stackLabel && (
          <span
            data-slot="pr-stack-indicator"
            className="rounded bg-secondary/90 px-1 py-px text-[10px] leading-none text-muted-foreground-1 tabular-nums"
          >
            {stackLabel}
          </span>
        )}
        {checks && (
          <span
            data-slot="pr-checks-dot"
            data-checks-state={checks.state}
            aria-label={checks.label}
            className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
          />
        )}
      </TooltipTrigger>
      <TooltipContent side="top" className="max-w-[300px]">
        <div className="flex flex-col gap-1 text-[11.5px]">
          <div className="flex flex-wrap items-center gap-1.5">
            <Icon className={cn("size-3 shrink-0", iconClass)} />
            <span className="font-medium">{stateLabel}</span>
            <span className="font-mono text-muted-foreground-2">
              {pr.fullRepo ? `${pr.fullRepo}#${pr.number}` : `#${pr.number}`}
            </span>
            {hasStack && (
              <span className="inline-flex items-center gap-0.5 rounded bg-secondary px-1 py-px font-mono text-[10px] text-muted-foreground-1 tabular-nums">
                <Layers className="size-2.5 shrink-0" />
                <span>
                  {pr.stackPosition}/{pr.stackSize}
                </span>
              </span>
            )}
          </div>
          {pr.title && (
            <p className="line-clamp-2 leading-snug text-foreground">{pr.title}</p>
          )}
          {(pr.headBranch || pr.additions || pr.deletions) && (
            <div className="flex items-center gap-2 text-[11px] text-muted-foreground-2 tabular-nums">
              {pr.headBranch && (
                <span className="truncate font-mono">
                  {pr.headBranch}
                  {pr.baseBranch ? ` → ${pr.baseBranch}` : ""}
                </span>
              )}
              {(pr.additions ?? 0) + (pr.deletions ?? 0) > 0 && (
                <span className="shrink-0 font-mono">
                  <span className="text-success">+{pr.additions ?? 0}</span>{" "}
                  <span className="text-destructive">−{pr.deletions ?? 0}</span>
                </span>
              )}
            </div>
          )}
          {(checks || review) && (
            <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground-2">
              {checks && (
                <span className="inline-flex items-center gap-1">
                  <span
                    className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
                  />
                  <span className={checks.textClass}>{checks.label}</span>
                </span>
              )}
              {review && (
                <span className="text-muted-foreground-1">{review.label}</span>
              )}
            </div>
          )}
        </div>
      </TooltipContent>
    </Tooltip>
  );
}
