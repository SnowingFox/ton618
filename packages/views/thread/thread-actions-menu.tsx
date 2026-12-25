import * as React from "react";
import { PanelRightClose, PanelRightOpen } from "lucide-react";
import { isWorkstream, type Project, type PullRequestInfo, type Thread } from "@ton618/core";
import { Pressable, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import type { DiffChangeStats, ThreadUsageTotals } from "./thread-metrics";
import { ThreadOverflowMenu } from "./thread-overflow-menu";
import {
  ThreadUsagePopover,
  type SubagentUsageItem,
} from "./thread-usage-popover";
import { WorkstreamHeaderPeople } from "../workstreams/workstream-header-people";

export type { SubagentUsageItem };

export interface ThreadTopBarActionsProps {
  thread?: Thread;
  /** Known from the route before `thread` loads so captain headers never flash a usage skeleton. */
  isCaptain?: boolean;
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
  onPromoteToCaptain: () => void;
  onCompact: () => void;
  onOpenChanges: () => void;
  onDelete: () => void;
  /** Open the Share popover on mount (screenshots, deep links). */
  shareOpen?: boolean;
}

/**
 * Right-side TopBar actions:
 * compact token + USD cost popover (`4.7M $0.39`) on regular threads, member avatars on
 * workstreams, `...` overflow menu (including Share) for thread operations, and the right
 * workspace panel toggle.
 */
export function ThreadTopBarActions({
  thread,
  isCaptain,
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
  onPromoteToCaptain,
  onCompact,
  onOpenChanges,
  onDelete,
  shareOpen,
}: ThreadTopBarActionsProps): React.JSX.Element {
  const workstream = isWorkstream(thread);
  const captain = Boolean(isCaptain ?? thread?.isCaptain);

  return (
    <div className="flex items-center gap-1">
      {/* Workstreams place member avatars here; all captains (personal + workstream) move usage to the composer footer (TON-240, TON-318). */}
      {workstream && thread ? (
        <WorkstreamHeaderPeople workstreamId={thread.id} />
      ) : !captain ? (
        <ThreadUsagePopover
          thread={thread}
          usage={usage}
          ownUsage={ownUsage}
          usageLoading={usageLoading}
          subagents={subagentUsage}
        />
      ) : null}

      {/* Overflow thread operations menu (`...`), including Share (TON-170, TON-318) */}
      {thread && (
        <ThreadOverflowMenu
          key={thread.id}
          thread={thread}
          isStreaming={isStreaming}
          tools={{ project, diffStats, hasWorkspaceFiles, onToggleFileTree, onRename, onPromoteToCaptain, onCompact, onOpenChanges, onDelete }}
          shareOpen={shareOpen}
        />
      )}

      {/* Persistent right workspace panel toggle (`Overview | Issues | Files | Setup`) */}
      {onToggleWorkspacePanel && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Pressable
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
