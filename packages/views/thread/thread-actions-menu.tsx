import * as React from "react";
import {
  Archive,
  Copy,
  Crown,
  FileDiff,
  FolderGit2,
  FolderTree,
  Link2,
  Minimize2,
  MoreHorizontal,
  PanelRightClose,
  PanelRightOpen,
  Pencil,
  Pin,
  PinOff,
  Trash2,
} from "lucide-react";
import type { Project, PullRequestInfo, Thread } from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatTokens } from "../common/format";
import { PullRequestBadge } from "../git/pr-badge";
import { useNavigation } from "../navigation";
import {
  formatCompactCost,
  type DiffChangeStats,
  type ThreadUsageTotals,
} from "./thread-metrics";

export interface ThreadTopBarActionsProps {
  thread?: Thread;
  project?: Project;
  /** PRs opened for this thread's branch or created during the thread. */
  pullRequests?: readonly PullRequestInfo[];
  usage: ThreadUsageTotals;
  diffStats: DiffChangeStats;
  isStreaming: boolean;
  fileTreeOpen: boolean;
  hasWorkspaceFiles: boolean;
  onToggleFileTree: () => void;
  workspacePanelOpen?: boolean;
  workspacePanelAttention?: boolean;
  onToggleWorkspacePanel?: () => void;
  onRename: () => void;
  onPinToggle: () => void;
  onPromoteToCaptain: () => void;
  onCompact: () => void;
  onOpenChanges: () => void;
  onArchiveToggle: () => void;
  onDelete: () => void;
}

/**
 * Right-side TopBar actions:
 * compact token + USD cost readout (`4.7M $0.39`) with detailed breakdown tooltip
 * and a `...` overflow menu for thread operations.
 */
export function ThreadTopBarActions({
  thread,
  project,
  pullRequests,
  usage,
  diffStats,
  isStreaming,
  fileTreeOpen,
  hasWorkspaceFiles,
  onToggleFileTree,
  workspacePanelOpen = false,
  workspacePanelAttention = false,
  onToggleWorkspacePanel,
  onRename,
  onPinToggle,
  onPromoteToCaptain,
  onCompact,
  onOpenChanges,
  onArchiveToggle,
  onDelete,
}: ThreadTopBarActionsProps): React.JSX.Element {
  const nav = useNavigation();

  const hasUsage = usage.totalTokens > 0 || usage.totalCostUsd > 0;
  const tokensLabel = formatTokens(usage.totalTokens);
  const costLabel = formatCompactCost(usage.totalCostUsd);

  const handleCopyLink = async () => {
    if (!thread) return;
    const url =
      typeof window !== "undefined"
        ? `${window.location.origin}/threads/${thread.id}`
        : `/threads/${thread.id}`;
    if (await copyText(url)) {
      toast.success("Copied thread link");
    }
  };

  const handleCopyId = async () => {
    if (!thread) return;
    if (await copyText(thread.id)) {
      toast.success("Copied thread ID");
    }
  };

  return (
    <div className="flex items-center gap-1">
      {/* Pull Request pill(s) associated with this branch or opened in the thread */}
      {pullRequests && pullRequests.length > 0 && (
        <div className="flex items-center gap-1 pr-0.5">
          {pullRequests.slice(0, 2).map((pr) => (
            <PullRequestBadge key={pr.url} pr={pr} variant="pill" />
          ))}
        </div>
      )}

      {/* Workspace File Tree toggle button */}
      {hasWorkspaceFiles && (
        <Tooltip>
          <TooltipTrigger
            render={
              <button
                type="button"
                onClick={onToggleFileTree}
                aria-pressed={fileTreeOpen}
                aria-label="Toggle workspace files"
                data-slot="file-tree-toggle"
                className={cn(
                  "inline-flex size-7 cursor-pointer items-center justify-center rounded-md outline-none transition-colors",
                  fileTreeOpen
                    ? "bg-secondary text-foreground"
                    : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                )}
              />
            }
          >
            <FolderTree className="size-3.5" />
          </TooltipTrigger>
          <TooltipContent side="bottom">
            {fileTreeOpen ? "Hide file tree" : "Browse workspace files"}
          </TooltipContent>
        </Tooltip>
      )}

      {/* Compact token & USD usage readout */}
      {hasUsage && (
        <Tooltip>
          <TooltipTrigger
            render={
              <span
                data-slot="thread-usage-summary"
                className="inline-flex h-7 cursor-default items-center gap-1.5 rounded-md px-2 text-[12px] tabular-nums transition-colors hover:bg-secondary/60"
              />
            }
          >
            <span className="font-medium text-foreground/85">{tokensLabel}</span>
            <span className="text-muted-foreground-2">{costLabel}</span>
          </TooltipTrigger>
          <TooltipContent side="bottom" className="p-2.5">
            <div className="flex min-w-[180px] flex-col gap-1 text-[11.5px] tabular-nums">
              <div className="flex items-center justify-between gap-4 font-medium text-foreground">
                <span>Thread usage</span>
                <span>{costLabel}</span>
              </div>
              <div className="flex items-center justify-between gap-4 text-muted-foreground-2">
                <span>Total tokens</span>
                <span>{usage.totalTokens.toLocaleString()}</span>
              </div>
              {usage.inputTokens > 0 && (
                <div className="flex items-center justify-between gap-4 text-muted-foreground-2">
                  <span>Input</span>
                  <span>{formatTokens(usage.inputTokens)}</span>
                </div>
              )}
              {usage.outputTokens > 0 && (
                <div className="flex items-center justify-between gap-4 text-muted-foreground-2">
                  <span>Output</span>
                  <span>{formatTokens(usage.outputTokens)}</span>
                </div>
              )}
              {usage.cacheReadTokens > 0 && (
                <div className="flex items-center justify-between gap-4 text-muted-foreground-2">
                  <span>Cache read</span>
                  <span>{formatTokens(usage.cacheReadTokens)}</span>
                </div>
              )}
              {usage.reasoningTokens > 0 && (
                <div className="flex items-center justify-between gap-4 text-muted-foreground-2">
                  <span>Reasoning</span>
                  <span>{formatTokens(usage.reasoningTokens)}</span>
                </div>
              )}
              <div className="mt-0.5 flex items-center justify-between gap-4 border-t border-border-1 pt-1 text-muted-foreground-3">
                <span>Turns</span>
                <span>{usage.turnCount}</span>
              </div>
            </div>
          </TooltipContent>
        </Tooltip>
      )}

      {/* Overflow thread operations menu (`...`) */}
      {thread && (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label="Thread actions"
                data-slot="thread-actions-trigger"
                className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary aria-expanded:text-foreground"
              />
            }
          >
            <MoreHorizontal className="size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent side="bottom" align="end" className="w-52">
            <DropdownMenuItem onClick={onPinToggle}>
              {thread.pinned ? (
                <>
                  <PinOff className="size-3.5" />
                  <span>Unpin</span>
                </>
              ) : (
                <>
                  <Pin className="size-3.5" />
                  <span>Pin</span>
                </>
              )}
            </DropdownMenuItem>

            <DropdownMenuItem onClick={onRename}>
              <Pencil className="size-3.5" />
              <span>Rename</span>
            </DropdownMenuItem>

            <DropdownMenuItem onClick={onOpenChanges}>
              <FileDiff className="size-3.5" />
              <span className="flex-1">Review changes</span>
              {diffStats.fileCount > 0 && (
                <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                  {diffStats.fileCount}
                </span>
              )}
            </DropdownMenuItem>

            <DropdownMenuItem onClick={onCompact} disabled={isStreaming}>
              <Minimize2 className="size-3.5" />
              <span>Compact context</span>
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            {project && (
              <DropdownMenuItem
                onClick={() => nav.push(`/projects/${project.id}`)}
              >
                <FolderGit2 className="size-3.5" />
                <span className="truncate">Open {project.name}</span>
              </DropdownMenuItem>
            )}

            {!thread.isCaptain && (
              <DropdownMenuItem onClick={onPromoteToCaptain}>
                <Crown className="size-3.5" />
                <span>Promote to Bot</span>
              </DropdownMenuItem>
            )}

            <DropdownMenuItem onClick={handleCopyLink}>
              <Link2 className="size-3.5" />
              <span>Copy link</span>
            </DropdownMenuItem>

            <DropdownMenuItem onClick={handleCopyId}>
              <Copy className="size-3.5" />
              <span>Copy thread ID</span>
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuItem onClick={onArchiveToggle}>
              <Archive className="size-3.5" />
              <span>{thread.archived ? "Unarchive" : "Archive"}</span>
            </DropdownMenuItem>

            <DropdownMenuItem variant="destructive" onClick={onDelete}>
              <Trash2 className="size-3.5" />
              <span>Delete thread</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}

      {/* Persistent right workspace panel toggle (`Overview | Issues | Files | Setup`) */}
      {onToggleWorkspacePanel && (
        <Tooltip>
          <TooltipTrigger
            render={
              <button
                type="button"
                onClick={onToggleWorkspacePanel}
                aria-pressed={workspacePanelOpen}
                aria-label={
                  workspacePanelOpen
                    ? "Hide workspace panel"
                    : "Show workspace panel"
                }
                data-slot="workspace-panel-toggle"
                className={cn(
                  "relative inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md outline-none transition-colors",
                  workspacePanelOpen
                    ? "bg-secondary text-foreground"
                    : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                )}
              />
            }
          >
            {workspacePanelOpen ? (
              <PanelRightClose className="size-4" />
            ) : (
              <PanelRightOpen className="size-4" />
            )}
            {workspacePanelAttention && !workspacePanelOpen && (
              <span
                aria-hidden="true"
                className="absolute top-1 right-1 size-1.5 rounded-full bg-foreground ring-2 ring-panel"
              />
            )}
          </TooltipTrigger>
          <TooltipContent side="bottom">
            {workspacePanelOpen
              ? "Hide workspace panel (⌘⇧B)"
              : "Show workspace panel (⌘⇧B)"}
          </TooltipContent>
        </Tooltip>
      )}
    </div>
  );
}
