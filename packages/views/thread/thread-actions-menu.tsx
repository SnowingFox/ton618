import * as React from "react";
import {
  Archive,
  Check,
  Cloud,
  Copy,
  Crown,
  FileDiff,
  FolderGit2,
  FolderTree,
  Laptop,
  Link2,
  Minimize2,
  MonitorSmartphone,
  MoreHorizontal,
  PanelRightClose,
  PanelRightOpen,
  Pencil,
  Pin,
  PinOff,
  Server,
  Settings,
  Trash2,
} from "lucide-react";
import {
  useMachines,
  useTargets,
  useUpdateThread,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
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
}

/**
 * Right-side TopBar actions:
 * compact token + USD cost popover (`4.7M $0.39`), `...` overflow menu for
 * thread/captain operations, and the right workspace panel toggle.
 */
export function ThreadTopBarActions({
  thread,
  project,
  usage,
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
}: ThreadTopBarActionsProps): React.JSX.Element {
  const nav = useNavigation();
  const [menuOpen, setMenuOpen] = React.useState(false);
  const updateThread = useUpdateThread();

  // Only load device list when the captain overflow menu is open.
  const targetsQuery = useTargets({ enabled: menuOpen && Boolean(thread?.isCaptain) });
  const machinesQuery = useMachines(undefined, {
    enabled: menuOpen && Boolean(thread?.isCaptain),
  });

  const deviceTargets = React.useMemo(
    () =>
      (targetsQuery.data ?? []).filter(
        (t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"),
      ),
    [targetsQuery.data],
  );
  const cloudMachines = React.useMemo(
    () => (machinesQuery.data ?? []).filter((m) => !m.optimistic),
    [machinesQuery.data],
  );
  const hasDevices = deviceTargets.length + cloudMachines.length > 0;

  const handleMoveToTarget = (targetId: string, name: string) => {
    if (!thread || isStreaming || updateThread.isPending) return;
    if (thread.targetId === targetId) return;
    updateThread.mutate(
      { id: thread.id, patch: { targetId } },
      {
        onSuccess: () => toast.success(`Moved to ${name}`),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleMoveToMachine = (machineId: string, name: string) => {
    if (!thread || isStreaming || updateThread.isPending) return;
    updateThread.mutate(
      { id: thread.id, patch: { machineId } },
      {
        onSuccess: () => toast.success(`Moved to ${name}`),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleCopyLink = async () => {
    if (!thread) return;
    const path = thread.isCaptain ? `/bots/${thread.id}` : `/threads/${thread.id}`;
    const url =
      typeof window !== "undefined" ? `${window.location.origin}${path}` : path;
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
        subagents={subagentUsage}
      />

      {/* Overflow operations menu (`...`) */}
      {thread && (
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={thread.isCaptain ? "Captain actions" : "Thread actions"}
                data-slot="thread-actions-trigger"
                className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary aria-expanded:text-foreground"
              />
            }
          >
            <MoreHorizontal className="size-4" />
          </DropdownMenuTrigger>

          {thread.isCaptain ? (
            /* Slimmed-down flat Captain header menu */
            <DropdownMenuContent
              side="bottom"
              align="end"
              data-slot="captain-actions-menu"
              className="w-52"
            >
              {hasDevices && (
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger disabled={isStreaming || updateThread.isPending}>
                    <MonitorSmartphone
                      strokeWidth={1.75}
                      className="size-3.5 text-muted-foreground-1"
                    />
                    <span>Move to a device</span>
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="w-52">
                    {deviceTargets.map((t) => {
                      const active = thread.targetId === t.id;
                      return (
                        <DropdownMenuItem
                          key={t.id}
                          disabled={isStreaming || updateThread.isPending}
                          onClick={() => handleMoveToTarget(t.id, t.name)}
                        >
                          {t.kind === "ssh" ? (
                            <Server
                              strokeWidth={1.75}
                              className="size-3.5 text-muted-foreground-1"
                            />
                          ) : (
                            <Laptop
                              strokeWidth={1.75}
                              className="size-3.5 text-muted-foreground-1"
                            />
                          )}
                          <span className="min-w-0 flex-1 truncate">{t.name}</span>
                          {active && <Check className="size-3.5 text-muted-foreground-2" />}
                        </DropdownMenuItem>
                      );
                    })}
                    {deviceTargets.length > 0 && cloudMachines.length > 0 && (
                      <DropdownMenuSeparator />
                    )}
                    {cloudMachines.map((m) => {
                      const active = Boolean(m.targetId && thread.targetId === m.targetId);
                      return (
                        <DropdownMenuItem
                          key={m.id}
                          disabled={isStreaming || updateThread.isPending}
                          onClick={() => handleMoveToMachine(m.id, m.name)}
                        >
                          <Cloud
                            strokeWidth={1.75}
                            className="size-3.5 text-muted-foreground-1"
                          />
                          <span className="min-w-0 flex-1 truncate">{m.name}</span>
                          {active && <Check className="size-3.5 text-muted-foreground-2" />}
                        </DropdownMenuItem>
                      );
                    })}
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              )}

              <DropdownMenuItem
                data-slot="captain-settings-item"
                onClick={() => openCaptainSettings(thread.id)}
              >
                <Settings strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Captain settings</span>
              </DropdownMenuItem>

              <DropdownMenuItem onClick={onPinToggle}>
                {thread.pinned ? (
                  <>
                    <PinOff strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                    <span>Unpin</span>
                  </>
                ) : (
                  <>
                    <Pin strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                    <span>Pin</span>
                  </>
                )}
              </DropdownMenuItem>

              <DropdownMenuItem onClick={handleCopyLink}>
                <Link2 strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Copy link</span>
              </DropdownMenuItem>

              <DropdownMenuSeparator />

              <DropdownMenuItem onClick={onArchiveToggle}>
                <Archive strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>{thread.archived ? "Unarchive" : "Archive"}</span>
                <DropdownMenuShortcut>A</DropdownMenuShortcut>
              </DropdownMenuItem>
            </DropdownMenuContent>
          ) : (
            <DropdownMenuContent side="bottom" align="end" className="w-52">
              <DropdownMenuItem onClick={onPinToggle}>
                {thread.pinned ? (
                  <>
                    <PinOff strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                    <span>Unpin</span>
                  </>
                ) : (
                  <>
                    <Pin strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                    <span>Pin</span>
                  </>
                )}
              </DropdownMenuItem>

              <DropdownMenuItem onClick={onRename}>
                <Pencil strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Rename</span>
              </DropdownMenuItem>

              <DropdownMenuItem onClick={onOpenChanges}>
                <FileDiff strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span className="flex-1">Review changes</span>
                {diffStats.fileCount > 0 && (
                  <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                    {diffStats.fileCount}
                  </span>
                )}
              </DropdownMenuItem>

              {hasWorkspaceFiles && onToggleFileTree && (
                <DropdownMenuItem onClick={onToggleFileTree}>
                  <FolderTree strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                  <span>Browse files</span>
                </DropdownMenuItem>
              )}

              <DropdownMenuItem onClick={onCompact} disabled={isStreaming}>
                <Minimize2 strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Compact context</span>
              </DropdownMenuItem>

              <DropdownMenuSeparator />

              {project && (
                <DropdownMenuItem
                  onClick={() => nav.push(`/projects/${project.id}`)}
                >
                  <FolderGit2 strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                  <span className="truncate">Open {project.name}</span>
                </DropdownMenuItem>
              )}

              <DropdownMenuItem onClick={onPromoteToCaptain}>
                <Crown strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Promote to Captain</span>
              </DropdownMenuItem>

              <DropdownMenuItem onClick={handleCopyLink}>
                <Link2 strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Copy link</span>
              </DropdownMenuItem>

              <DropdownMenuItem onClick={handleCopyId}>
                <Copy strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>Copy thread ID</span>
              </DropdownMenuItem>

              <DropdownMenuSeparator />

              <DropdownMenuItem onClick={onArchiveToggle}>
                <Archive strokeWidth={1.75} className="size-3.5 text-muted-foreground-1" />
                <span>{thread.archived ? "Unarchive" : "Archive"}</span>
                <DropdownMenuShortcut>A</DropdownMenuShortcut>
              </DropdownMenuItem>

              <DropdownMenuItem variant="destructive" onClick={onDelete}>
                <Trash2 strokeWidth={1.75} className="size-3.5" />
                <span>Delete thread</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          )}
        </DropdownMenu>
      )}

      {/* Persistent right workspace panel toggle */}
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
