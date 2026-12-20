import * as React from "react";
import { ExternalLink, GitBranch, Layers } from "lucide-react";
import { safeHttpUrl, usePlatform, type PullRequestInfo } from "@ton618/core";
import {
  Pressable,
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  cn,
} from "@ton618/ui";
import {
  formatPRReviewDecision,
  prChecksMeta,
  prStateMeta,
} from "../git/pr-badge";
import { formatPRLabel } from "../git/pr-refs";
import { INLINE_ENTITY_CHIP_CLASS } from "./entity-chip-styles";

export interface PREntityChipProps {
  pr: PullRequestInfo;
  className?: string;
}

export interface PRHoverCardBodyProps {
  pr: PullRequestInfo;
  onOpenExternal: (e: React.MouseEvent) => void;
}

export function PRHoverCardBody({
  pr,
  onOpenExternal,
}: PRHoverCardBodyProps): React.JSX.Element {
  const { label: stateLabel, iconClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const review = formatPRReviewDecision(pr.reviewDecision);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const fullRef = pr.fullRepo
    ? `${pr.fullRepo}#${pr.number}`
    : pr.repo
      ? `${pr.repo}#${pr.number}`
      : `#${pr.number}`;
  const hasLineStats = (pr.additions ?? 0) + (pr.deletions ?? 0) > 0;
  const safeUrl = safeHttpUrl(pr.url);

  return (
    <>
      <div className="flex flex-col gap-2 px-4 py-3.5">
        {/* Header: flat state icon + label + repo#num on left, flat checks on right */}
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption">
            <Icon className={cn("size-3.5 shrink-0", iconClass)} />
            <span className={cn("shrink-0 font-medium", iconClass)}>
              {stateLabel}
            </span>
            <span className="min-w-0 truncate font-mono text-muted-foreground-2 tabular-nums">
              {fullRef}
            </span>
          </div>
          {checks && (
            <span className="inline-flex shrink-0 items-center gap-1 text-micro">
              <span
                className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
              />
              <span className={checks.textClass}>{checks.shortLabel}</span>
            </span>
          )}
        </div>

        {/* PR title */}
        {pr.title &&
          (safeUrl ? (
            <a
              href={safeUrl}
              target="_blank"
              rel="noopener noreferrer"
              onClick={onOpenExternal}
              className="line-clamp-2 text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline"
            >
              {pr.title}
            </a>
          ) : (
            <p className="line-clamp-2 text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground">
              {pr.title}
            </p>
          ))}

        {/* Branch flow & stack layer */}
        {(pr.baseBranch || pr.headBranch || hasStack) && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-muted-foreground-2">
            {(pr.baseBranch || pr.headBranch) && (
              <span className="inline-flex min-w-0 items-center gap-1">
                <GitBranch className="size-3 shrink-0" />
                <span className="truncate font-mono">
                  {pr.baseBranch && pr.headBranch
                    ? `${pr.baseBranch} ← ${pr.headBranch}`
                    : pr.headBranch || pr.baseBranch}
                </span>
              </span>
            )}
            {hasStack && (
              <span className="inline-flex shrink-0 items-center gap-1 tabular-nums">
                <Layers className="size-3 shrink-0" />
                <span>
                  Layer {pr.stackPosition} of {pr.stackSize}
                </span>
              </span>
            )}
          </div>
        )}

        {/* +additions −deletions & review decision */}
        {(hasLineStats || review) && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-micro">
            {hasLineStats && (
              <span className="font-mono tabular-nums">
                <span className="text-success">+{pr.additions ?? 0}</span>{" "}
                <span className="text-destructive">−{pr.deletions ?? 0}</span>
              </span>
            )}
            {hasLineStats && review && (
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
            )}
            {review && (
              <span className="font-medium text-muted-foreground-1">
                {review.label}
              </span>
            )}
          </div>
        )}
      </div>

      {/* Footer CTA */}
      {safeUrl && (
        <a
          href={safeUrl}
          target="_blank"
          rel="noopener noreferrer"
          onClick={onOpenExternal}
          className="group/cta flex items-center justify-between border-t-[0.5px] border-border-1/70 px-4 py-2.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/45 hover:text-foreground"
        >
          <span>Open on GitHub</span>
          <ExternalLink className="size-3 transition-transform duration-150 group-hover/cta:translate-x-0.5" />
        </a>
      )}
    </>
  );
}

export function PREntityChip({
  pr,
  className,
}: PREntityChipProps): React.JSX.Element {
  const platform = usePlatform();
  const [open, setOpen] = React.useState(false);

  const { iconClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const stackShort = hasStack ? `${pr.stackPosition}/${pr.stackSize}` : null;
  const chipLabel = formatPRLabel(pr, false);
  const safeUrl = safeHttpUrl(pr.url);

  const handleOpenExternal = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    if (safeUrl) void platform.openExternal(safeUrl);
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          safeUrl ? (
            <a
              href={safeUrl}
              target="_blank"
              rel="noopener noreferrer"
              data-slot="pr-entity-chip"
              data-pr-state={pr.state}
              onClick={handleOpenExternal}
              className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
            />
          ) : (
            <Pressable
              type="button"
              data-slot="pr-entity-chip"
              data-pr-state={pr.state}
              className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
            />
          )
        }
      >
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", iconClass)} />
        <span data-chip-label className="self-baseline tabular-nums">
          {chipLabel}
        </span>
        {stackShort && (
          <span
            data-slot="pr-entity-stack"
            className="text-[10.5px] leading-none font-normal text-muted-foreground-2 no-underline tabular-nums"
          >
            {stackShort}
          </span>
        )}
        {checks && (
          <span
            data-slot="pr-entity-checks"
            data-checks-state={checks.state}
            aria-label={checks.label}
            className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
          />
        )}
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[320px] overflow-hidden p-0"
      >
        <PRHoverCardBody pr={pr} onOpenExternal={handleOpenExternal} />
      </PreviewCardContent>
    </PreviewCard>
  );
}
