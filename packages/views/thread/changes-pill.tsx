import * as React from "react";
import {
  AutoWidth,
  NumberRoll,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import type { DiffChangeStats } from "./thread-metrics";

/**
 * Subtle segmented donut ring for the changes pill:
 * muted green arc = additions, muted red arc = deletions, muted amber arc = paired modifications.
 */
export function ChangesDonutRing({
  additions,
  deletions,
  modified,
  size = 14,
}: {
  additions: number;
  deletions: number;
  modified: number;
  size?: number;
}): React.JSX.Element {
  const r = 5.4;
  const cx = 8;
  const cy = 8;
  const circumference = 2 * Math.PI * r;

  const pureAdd = Math.max(0, additions - modified);
  const pureDel = Math.max(0, deletions - modified);
  const total = pureAdd + pureDel + modified;

  const segments: Array<{ len: number; color: string }> = [];
  if (total > 0) {
    const gap = 1.6;
    const raw = [
      { count: pureAdd, color: "var(--diff-add)" },
      { count: modified, color: "var(--warning-fg)" },
      { count: pureDel, color: "var(--diff-del)" },
    ].filter((s) => s.count > 0);
    const totalGap = raw.length > 1 ? raw.length * gap : 0;
    const usable = Math.max(0, circumference - totalGap);
    for (const seg of raw) {
      segments.push({
        len: Math.max(1.4, (seg.count / total) * usable),
        color: seg.color,
      });
    }
  }

  let offset = 0;
  const gap = segments.length > 1 ? 1.6 : 0;

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      aria-hidden="true"
      className="shrink-0 -rotate-90"
    >
      <circle
        cx={cx}
        cy={cy}
        r={r}
        fill="none"
        stroke="currentColor"
        strokeOpacity={0.12}
        strokeWidth={1.65}
      />
      {segments.map((seg, idx) => {
        const dashOffset = -offset;
        offset += seg.len + gap;
        return (
          <circle
            key={idx}
            cx={cx}
            cy={cy}
            r={r}
            fill="none"
            stroke={seg.color}
            strokeOpacity={0.72}
            strokeWidth={1.65}
            strokeLinecap="round"
            strokeDasharray={`${seg.len} ${circumference}`}
            strokeDashoffset={dashOffset}
          />
        );
      })}
      <circle cx={cx} cy={cy} r={1.5} fill="currentColor" fillOpacity={0.28} />
    </svg>
  );
}

export interface ComposerChangesPillProps {
  stats: DiffChangeStats;
  active: boolean;
  onClick: () => void;
  className?: string;
}

/**
 * Compact changes pill docked above the composer (`◉ +59 -23 ~21`).
 * Clicking toggles the Changes / Review panel.
 */
export function ComposerChangesPill({
  stats,
  active,
  onClick,
  className,
}: ComposerChangesPillProps): React.JSX.Element | null {
  const presentAtMountRef = React.useRef(stats.hasChanges);
  if (!stats.hasChanges) return null;

  const tooltipSummary = [
    `${stats.fileCount} ${stats.fileCount === 1 ? "file" : "files"} changed`,
    stats.additions > 0 ? `+${stats.additions}` : null,
    stats.deletions > 0 ? `-${stats.deletions}` : null,
    stats.modified > 0 ? `~${stats.modified} modified` : null,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <button
            type="button"
            onClick={onClick}
            aria-pressed={active}
            data-slot="composer-changes-pill"
            className={cn(
              !presentAtMountRef.current && "glass-rise-in",
              "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 font-mono text-[11.5px] tabular-nums shadow-[var(--sh-card)] outline-none transition-colors",
              active
                ? "border-border-2 bg-secondary text-foreground"
                : "border-[var(--card-hairline)] bg-card text-muted-foreground-1 hover:border-border-2 hover:text-foreground",
              className,
            )}
          />
        }
      >
        <ChangesDonutRing
          additions={stats.additions}
          deletions={stats.deletions}
          modified={stats.modified}
        />
        {/* The label eases to its new width when the counts change (TON-161). */}
        <AutoWidth innerClassName="gap-1.5 font-normal">
          {stats.additions > 0 && (
            <NumberRoll
              value={stats.additions}
              prefix="+"
              className="text-diff-add/80"
            />
          )}
          {stats.deletions > 0 && (
            <NumberRoll
              value={stats.deletions}
              prefix="-"
              className="text-diff-del/80"
            />
          )}
          {stats.modified > 0 && (
            <span className="text-warning-fg/80">~{stats.modified}</span>
          )}
          {stats.additions === 0 && stats.deletions === 0 && (
            <span className="text-muted-foreground-1">
              {stats.fileCount} {stats.fileCount === 1 ? "file" : "files"}
            </span>
          )}
        </AutoWidth>
      </TooltipTrigger>
      <TooltipContent side="top">
        {active ? "Hide Changes Review" : `Review Changes (${tooltipSummary})`}
      </TooltipContent>
    </Tooltip>
  );
}
