import * as React from "react";
import {
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Circle,
  Copy,
} from "lucide-react";
import {
  Pressable,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  fileStatusBadge,
  splitFilePath,
  type ReviewFileItem,
} from "./git-diff-model";
import { DiffPatchViewer } from "./git-diff-patch-viewer";

export interface FileDiffCardProps {
  item: ReviewFileItem;
  collapsed: boolean;
  reviewed: boolean;
  highlighted: boolean;
  mode: "unified" | "split";
  wrap: boolean;
  onToggleCollapse: () => void;
  onToggleReviewed: () => void;
  cardRef?: (el: HTMLDivElement | null) => void;
}

export function FileDiffCard({
  item,
  collapsed,
  reviewed,
  highlighted,
  mode,
  wrap,
  onToggleCollapse,
  onToggleReviewed,
  cardRef,
}: FileDiffCardProps): React.JSX.Element {
  const badge = fileStatusBadge(item.status);
  const { dir, name } = splitFilePath(item.path);
  const [copied, setCopied] = React.useState(false);

  const handleCopyPath = async (e: React.MouseEvent) => {
    e.stopPropagation();
    if (await copyText(item.path)) {
      setCopied(true);
      toast.success("Copied file path");
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div
      ref={cardRef}
      data-slot="review-file-card"
      data-file-path={item.path}
      className={cn(
        "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] bg-card shadow-card transition-colors",
        highlighted
          ? "border-ring/50 ring-1 ring-ring/20"
          : "border-card-hairline",
        reviewed && "opacity-75",
      )}
    >
      {/* Sticky file header */}
      <div className="sticky top-0 z-[2] flex h-9 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-card/95 px-2.5 backdrop-blur-xs">
        <Pressable
          type="button"
          onClick={onToggleCollapse}
          aria-expanded={!collapsed}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none"
        >
          {collapsed ? (
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
          ) : (
            <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-3" />
          )}
          <span className="min-w-0 truncate font-mono text-[12.5px]">
            {item.oldPath && (
              <span className="text-muted-foreground-3">
                {item.oldPath} →{" "}
              </span>
            )}
            {dir && <span className="text-muted-foreground-2">{dir}</span>}
            <span className="font-semibold text-foreground">{name}</span>
          </span>
        </Pressable>

        <div className="flex shrink-0 items-center gap-2">
          {/* +add -del ~mod stats */}
          <span className="inline-flex items-center gap-1.5 font-mono text-[11.5px] font-normal tabular-nums">
            {item.additions > 0 && (
              <span className="text-diff-add/85">+{item.additions}</span>
            )}
            {item.deletions > 0 && (
              <span className="text-diff-del/85">-{item.deletions}</span>
            )}
            {item.modified > 0 && (
              <span className="text-warning-fg/85">~{item.modified}</span>
            )}
          </span>

          {/* Status letter box (M / A / D / R / ?) */}
          <span
            title={badge.label}
            className={cn(
              "inline-flex size-5 shrink-0 items-center justify-center rounded border font-mono text-[10.5px] font-semibold",
              badge.className,
            )}
          >
            {badge.letter}
          </span>

          {/* Copy path */}
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={handleCopyPath}
                  aria-label="Copy file path"
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              {copied ? (
                <Check className="size-3 text-success" />
              ) : (
                <Copy className="size-3" />
              )}
            </TooltipTrigger>
            <TooltipContent side="top">Copy path</TooltipContent>
          </Tooltip>

          {/* Mark reviewed toggle */}
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onToggleReviewed();
                  }}
                  aria-pressed={reviewed}
                  aria-label={reviewed ? "Mark unreviewed" : "Mark reviewed"}
                  className={cn(
                    "inline-flex size-6 cursor-pointer items-center justify-center rounded transition-colors hover:bg-secondary",
                    reviewed
                      ? "text-success"
                      : "text-muted-foreground-3 hover:text-foreground",
                  )}
                />
              }
            >
              {reviewed ? (
                <CheckCircle2 className="size-3.5" />
              ) : (
                <Circle className="size-3.5" />
              )}
            </TooltipTrigger>
            <TooltipContent side="top">
              {reviewed ? "Reviewed (click to unmark)" : "Mark as reviewed"}
            </TooltipContent>
          </Tooltip>
        </div>
      </div>

      {/* Patch body */}
      {!collapsed && (
        <div className="bg-background/40">
          {item.patch ? (
            <DiffPatchViewer
              filePath={item.path}
              patch={item.patch}
              mode={mode}
              wrap={wrap}
            />
          ) : (
            <div className="px-4 py-3 text-caption text-muted-foreground-2">
              {item.status === "untracked"
                ? "Untracked file — stage or open in editor to inspect full contents."
                : "No textual diff available for this file."}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export interface DiffFileRailProps {
  items: readonly ReviewFileItem[];
  reviewedMap: Record<string, boolean>;
  reviewedCount: number;
  activePath: string | null;
  onSelectFile: (path: string) => void;
}

export function DiffFileRail({
  items,
  reviewedMap,
  reviewedCount,
  activePath,
  onSelectFile,
}: DiffFileRailProps): React.JSX.Element {
  return (
    <div className="flex w-56 shrink-0 flex-col border-r-[0.5px] border-border-1">
      <div className="flex items-center justify-between border-b-[0.5px] border-border-1 px-3 py-2 text-[11px] font-medium text-muted-foreground-2">
        <span>Files ({items.length})</span>
        <span className="tabular-nums text-muted-foreground-3">
          {reviewedCount}/{items.length}
        </span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {items.map((item) => {
          const badge = fileStatusBadge(item.status);
          const { name } = splitFilePath(item.path);
          const isReviewed = Boolean(reviewedMap[item.path]);
          const isActive = activePath === item.path;
          return (
            <Pressable
              key={item.path}
              type="button"
              title={item.path}
              onClick={() => onSelectFile(item.path)}
              className={cn(
                "flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left text-[12px] transition-colors",
                isActive
                  ? "bg-row-active text-foreground"
                  : "text-foreground/85 hover:bg-row-hover",
                isReviewed && "opacity-60",
              )}
            >
              <span
                className={cn(
                  "inline-flex size-4 shrink-0 items-center justify-center rounded border font-mono text-[9.5px] font-semibold",
                  badge.className,
                )}
              >
                {badge.letter}
              </span>
              <span className="min-w-0 flex-1 truncate font-mono text-[11.5px]">
                {name}
              </span>
              {isReviewed ? (
                <CheckCircle2 className="size-3 shrink-0 text-success" />
              ) : (
                <span className="flex shrink-0 items-center gap-1 font-mono text-[10.5px] tabular-nums">
                  {item.additions > 0 && (
                    <span className="text-diff-add">
                      +{item.additions}
                    </span>
                  )}
                  {item.deletions > 0 && (
                    <span className="text-diff-del">
                      -{item.deletions}
                    </span>
                  )}
                </span>
              )}
            </Pressable>
          );
        })}
      </div>
    </div>
  );
}
