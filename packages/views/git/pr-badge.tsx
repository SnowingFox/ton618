import * as React from "react";
import {
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
} from "lucide-react";
import { usePlatform, type PullRequestInfo, type PullRequestState } from "@ton618/core";
import { Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { formatPRLabel } from "./pr-refs";

function prStateMeta(state: PullRequestState): {
  label: string;
  iconClass: string;
  Icon: React.ComponentType<{ className?: string }>;
} {
  switch (state) {
    case "merged":
      return {
        label: "Merged",
        iconClass: "text-purple-600 dark:text-purple-400",
        Icon: GitMerge,
      };
    case "draft":
      return {
        label: "Draft",
        iconClass: "text-muted-foreground-2",
        Icon: GitPullRequestDraft,
      };
    case "closed":
      return {
        label: "Closed",
        iconClass: "text-destructive",
        Icon: GitPullRequestClosed,
      };
    case "open":
    default:
      return {
        label: "Open",
        iconClass: "text-success",
        Icon: GitPullRequest,
      };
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
 * Clickable Capy-style GitHub Pull Request badge (`⑂ repo#137` or `⑂ #137`)
 * with semantic state icon/color and detailed hover tooltip.
 */
export function PullRequestBadge({
  pr,
  compact = false,
  variant = "inline",
  className,
}: PullRequestBadgeProps): React.JSX.Element {
  const platform = usePlatform();
  const { label: stateLabel, iconClass, Icon } = prStateMeta(pr.state);
  const text = formatPRLabel(pr, compact);

  const handleClick = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    void platform.openExternal(pr.url);
  };

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <a
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            onClick={handleClick}
            data-slot="pr-badge"
            data-pr-state={pr.state}
            className={cn(
              "inline-flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap font-mono tabular-nums outline-none transition-colors",
              variant === "pill"
                ? "h-6 rounded-md border-[0.5px] border-border-1 bg-secondary/50 px-1.5 text-[11.5px] text-foreground/85 hover:border-border-2 hover:bg-secondary hover:text-foreground"
                : "rounded-sm px-0.5 text-[11.5px] text-muted-foreground-2 hover:text-foreground hover:underline",
              className,
            )}
          />
        }
      >
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", iconClass)} />
        <span>{text}</span>
      </TooltipTrigger>
      <TooltipContent side="top" className="max-w-[300px]">
        <div className="flex flex-col gap-0.5 text-[11.5px]">
          <div className="flex items-center gap-1.5">
            <Icon className={cn("size-3 shrink-0", iconClass)} />
            <span className="font-medium">{stateLabel}</span>
            <span className="font-mono text-muted-foreground-2">
              {pr.fullRepo ? `${pr.fullRepo}#${pr.number}` : `#${pr.number}`}
            </span>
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
        </div>
      </TooltipContent>
    </Tooltip>
  );
}
