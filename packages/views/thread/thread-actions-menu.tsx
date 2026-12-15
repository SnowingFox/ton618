import * as React from "react";
import {
  Archive,
  Copy,
  ChevronRight,
  MonitorSmartphone,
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
  Settings2,
  Trash2,
} from "lucide-react";
import { useThreadAccess, type Project, type PullRequestInfo, type Thread } from "@ton618/core";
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
import { openCaptainSettings } from "../captains/captain-settings-store";
import { useNavigation } from "../navigation";
import type { DiffChangeStats, ThreadUsageTotals } from "./thread-metrics";
import { ThreadSharePopover } from "./thread-share-popover";
import {
  ThreadUsagePopover,
  type SubagentUsageItem,
} from "./thread-usage-popover";

export type { SubagentUsageItem };

export interface ThreadTopBarActionsProps {
  thread?: Thread;
  project?: Project;
  /** PRs opened for this thread's branch or created during the thread. */
  pullRequests?: readonly PullRequestInfo[];
  usage: ThreadUsageTotals;
  /** Captain usage of this thread alone (the crew rows add up to `usage`). */
  ownUsage?: ThreadUsageTotals;
  usageLoading?: boolean;
  subagentUsage?: readonly SubagentUsageItem[];
  diffStats: DiffChangeStats;
  isStreaming: boolean;
  fileTreeOpen?: boolean;
  hasWorkspaceFiles?: boolean;
  onToggleFileTree?: () => void;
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
  /** Open the Share popover on mount (screenshots, deep links). */
  shareOpen?: boolean;
}

/**
 * Right-side TopBar actions:
 * compact token + USD cost popover (`4.7M $0.39`), `...` overflow menu for
 * thread operations, and the right workspace panel toggle.
 */
export function ThreadTopBarActions({
  thread,
  project,
  usage,
  ownUsage,
  usageLoading,
  subagentUsage,
  diffStats,
  isStreaming,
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
  shareOpen,
}: ThreadTopBarActionsProps): React.JSX.Element {
  const nav = useNavigation();
  // TON-116: read-only viewers keep copy/open actions; everything that changes the thread hides.
  const access = useThreadAccess(thread);

  const handleCopyLink = async () => {
    if (!thread) return;
    const path = `/${thread.isCaptain ? "bots" : "threads"}/${thread.id}`;
    const url = typeof window !== "undefined" ? `${window.location.origin}${path}` : path;
    if (await copyText(url)) {
      toast.success(thread.isCaptain ? "Copied captain link" : "Copied thread link");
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
      {/* Compact token & USD usage popover */}
      <ThreadUsagePopover
        thread={thread}
        usage={usage}
        ownUsage={ownUsage}
        usageLoading={usageLoading}
        subagents={subagentUsage}
      />

      {/* Sharing: general access, editors, copy link */}
      {thread && <ThreadSharePopover key={thread.id} thread={thread} defaultOpen={shareOpen} />}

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
          <DropdownMenuContent side="bottom" align="end" className={cn("w-52", thread.isCaptain && "flat-overlay [&_svg]:stroke-[1.75] [&_svg]:text-muted-foreground-1")}>
            {thread.isCaptain && access.canEdit && (
              <>
                <DropdownMenuItem onClick={() => openCaptainSettings(thread.id, "environment")}>
                  <MonitorSmartphone className="size-3.5" />
                  <span className="flex-1">Move to a device</span>
                  <ChevronRight className="size-3.5" />
                </DropdownMenuItem>
                <DropdownMenuItem data-slot="captain-settings-item" onClick={() => openCaptainSettings(thread.id)}>
                  <Settings2 className="size-3.5" />
                  <span>Captain settings</span>
                </DropdownMenuItem>
              </>
            )}

            {access.canEdit && (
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
            )}

            {!thread.isCaptain && (
              <>
                {access.canEdit && (
                  <DropdownMenuItem onClick={onRename}>
                    <Pencil className="size-3.5" />
                    <span>Rename</span>
                  </DropdownMenuItem>
                )}

                <DropdownMenuItem onClick={onOpenChanges}>
                  <FileDiff className="size-3.5" />
                  <span className="flex-1">Review changes</span>
                  {diffStats.fileCount > 0 && (
                    <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                      {diffStats.fileCount}
                    </span>
                  )}
                </DropdownMenuItem>

                {hasWorkspaceFiles && onToggleFileTree && (
                  <DropdownMenuItem onClick={onToggleFileTree}>
                    <FolderTree className="size-3.5" />
                    <span>Browse files</span>
                  </DropdownMenuItem>
                )}

                {access.canEdit && (
                  <DropdownMenuItem onClick={onCompact} disabled={isStreaming}>
                    <Minimize2 className="size-3.5" />
                    <span>Compact context</span>
                  </DropdownMenuItem>
                )}

                <DropdownMenuSeparator />

                {project && (
                  <DropdownMenuItem
                    onClick={() => nav.push(`/projects/${project.id}`)}
                  >
                    <FolderGit2 className="size-3.5" />
                    <span className="truncate">Open {project.name}</span>
                  </DropdownMenuItem>
                )}

                {access.canEdit && (
                  <DropdownMenuItem onClick={onPromoteToCaptain}>
                    <Crown className="size-3.5" />
                    <span>Promote to Captain</span>
                  </DropdownMenuItem>
                )}
              </>
            )}

            <DropdownMenuItem onClick={handleCopyLink}>
              <Link2 className="size-3.5" />
              <span>Copy link</span>
            </DropdownMenuItem>

            {!thread.isCaptain && (
              <DropdownMenuItem onClick={handleCopyId}>
                <Copy className="size-3.5" />
                <span>Copy thread ID</span>
              </DropdownMenuItem>
            )}

            {(access.canArchive || (access.canDelete && !thread.isCaptain)) && <DropdownMenuSeparator />}

            {access.canArchive && (
              <DropdownMenuItem onClick={onArchiveToggle}>
                <Archive className="size-3.5" />
                <span>{thread.archived ? "Unarchive" : "Archive"}</span>
              </DropdownMenuItem>
            )}

            {!thread.isCaptain && access.canDelete && (
              <DropdownMenuItem variant="destructive" onClick={onDelete}>
                <Trash2 className="size-3.5" />
                <span>Delete thread</span>
              </DropdownMenuItem>
            )}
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
